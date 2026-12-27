package commands

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"aegis/clients/cli/internal/api"
	"aegis/clients/cli/internal/formatter"
)

// maxSecretInput — сколько байт максимум читаем из stdin (лимит сервера — 64 КиБ).
const maxSecretInput = 64 << 10

const vaultUsage = `vault <subcommand>

Subcommands:
  put [--ttl 1h] <name> [value]   save a secret (value is read from stdin if omitted)
  get <name>                      print the secret value
  list                            list secrets (names and expiry, no values)
  delete <name>                   delete a secret`

// runVault — диспетчер подкоманд `aegis-cli vault ...`.
func runVault(ctx context.Context, a *app, args []string) error {
	if len(args) == 0 {
		fmt.Fprintf(a.stderr, "Usage: aegis-cli %s\n", vaultUsage)
		return usagef("vault: subcommand is required")
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "put", "set":
		return vaultPut(ctx, a, rest)
	case "get":
		return vaultGet(ctx, a, rest)
	case "list", "ls":
		return vaultList(ctx, a, rest)
	case "delete", "rm":
		return vaultDelete(ctx, a, rest)
	case "-h", "--help", "help":
		fmt.Fprintf(a.stdout, "Usage: aegis-cli %s\n", vaultUsage)
		return nil
	}
	return usagef("vault: unknown subcommand %q", sub)
}

func vaultPut(ctx context.Context, a *app, args []string) error {
	fs := a.newFlagSet("vault put", "vault put [--ttl 1h] <name> [value]")
	ttl := fs.String("ttl", "", "time to live, e.g. 30m, 1h, 24h (default: server default)")
	pos, err := parseArgs(fs, args)
	if err != nil {
		return err
	}
	if len(pos) < 1 || len(pos) > 2 {
		return usagef("vault put: expected <name> [value]")
	}
	if *ttl != "" {
		// Проверяем формат до отправки, чтобы дать понятную ошибку сразу.
		if _, err := time.ParseDuration(*ttl); err != nil {
			return usagef("vault put: invalid --ttl %q (examples: 30m, 1h, 24h)", *ttl)
		}
	}

	name := pos[0]
	var value string
	if len(pos) == 2 {
		value = pos[1]
		fmt.Fprintln(a.stderr, "warning: a secret passed as an argument stays in shell history; prefer stdin")
	} else if value, err = a.readSecret(); err != nil {
		return err
	}
	if value == "" {
		return usagef("vault put: secret value is empty")
	}

	c, err := a.api()
	if err != nil {
		return err
	}
	meta, err := c.PutSecret(ctx, name, value, *ttl)
	if err != nil {
		return err
	}
	return a.print(meta, func() error {
		_, err := fmt.Fprintf(a.stdout, "secret %q saved, expires %s (in %s)\n",
			meta.Name, formatter.Time(meta.ExpiresAt), formatter.Until(meta.ExpiresAt, time.Now()))
		return err
	})
}

// readSecret читает значение секрета из stdin.
//
// Если stdin — терминал, показываем подсказку и читаем одну строку.
// Если stdin — pipe или файл (echo ... | aegis-cli vault put x), читаем всё.
// Завершающий перевод строки отрезаем: его добавляют echo и редакторы.
func (a *app) readSecret() (string, error) {
	if f, ok := a.stdin.(*os.File); ok && isTerminal(f) {
		fmt.Fprint(a.stderr, "Secret value (input is visible): ")
		line, err := bufio.NewReader(io.LimitReader(f, maxSecretInput+1)).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", fmt.Errorf("read secret: %w", err)
		}
		return strings.TrimRight(line, "\r\n"), nil
	}

	data, err := io.ReadAll(io.LimitReader(a.stdin, maxSecretInput+1))
	if err != nil {
		return "", fmt.Errorf("read secret from stdin: %w", err)
	}
	if len(data) > maxSecretInput {
		return "", usagef("vault put: secret is larger than %d bytes", maxSecretInput)
	}
	return strings.TrimRight(string(data), "\r\n"), nil
}

// isTerminal: у терминала (в отличие от pipe и файла) режим «символьное устройство».
func isTerminal(f *os.File) bool {
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

func vaultGet(ctx context.Context, a *app, args []string) error {
	fs := a.newFlagSet("vault get", "vault get <name>")
	pos, err := parseArgs(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return usagef("vault get: expected exactly one <name>")
	}
	c, err := a.api()
	if err != nil {
		return err
	}
	secret, err := c.GetSecret(ctx, pos[0])
	if err != nil {
		if api.IsNotFound(err) {
			return fmt.Errorf("secret %q not found (or expired)", pos[0])
		}
		return err
	}
	// В табличном режиме печатаем только значение — удобно для скриптов:
	// PASSWORD=$(aegis-cli vault get db-password)
	return a.print(secret, func() error {
		_, err := fmt.Fprintln(a.stdout, secret.Value)
		return err
	})
}

func vaultList(ctx context.Context, a *app, args []string) error {
	fs := a.newFlagSet("vault list", "vault list")
	if _, err := parseArgs(fs, args); err != nil {
		return err
	}
	c, err := a.api()
	if err != nil {
		return err
	}
	secrets, err := c.ListSecrets(ctx)
	if err != nil {
		return err
	}
	return a.print(secrets, func() error {
		if len(secrets) == 0 {
			_, err := fmt.Fprintln(a.stdout, "no secrets")
			return err
		}
		now := time.Now()
		rows := make([][]string, 0, len(secrets))
		for _, s := range secrets {
			rows = append(rows, []string{s.Name, formatter.Time(s.CreatedAt), formatter.Time(s.ExpiresAt), formatter.Until(s.ExpiresAt, now)})
		}
		return formatter.WriteTable(a.stdout, []string{"NAME", "CREATED", "EXPIRES", "TTL LEFT"}, rows)
	})
}

func vaultDelete(ctx context.Context, a *app, args []string) error {
	fs := a.newFlagSet("vault delete", "vault delete <name>")
	pos, err := parseArgs(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return usagef("vault delete: expected exactly one <name>")
	}
	c, err := a.api()
	if err != nil {
		return err
	}
	if err := c.DeleteSecret(ctx, pos[0]); err != nil {
		if api.IsNotFound(err) {
			return fmt.Errorf("secret %q not found (or expired)", pos[0])
		}
		return err
	}
	return a.print(map[string]string{"deleted": pos[0]}, func() error {
		_, err := fmt.Fprintf(a.stdout, "secret %q deleted\n", pos[0])
		return err
	})
}
