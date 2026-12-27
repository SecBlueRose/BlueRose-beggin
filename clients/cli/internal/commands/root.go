// Package commands — команды CLI-утилиты aegis-cli.
//
// Одна команда — один файл:
//   - root.go    — глобальные флаги, разбор аргументов, функция Execute;
//   - vault.go   — aegis-cli vault ...   (Aegis Vault: секреты с TTL);
//   - monitor.go — aegis-cli monitor ... (Aegis Monitor: контейнеры и логи).
//
// CLI написан на стандартном пакете flag без внешних библиотек (cobra и т.п.):
// команд немного, а ноль зависимостей = нечего обновлять и проверять
// на уязвимости в цепочке поставок.
package commands

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"time"

	"aegis/clients/cli/internal/api"
	"aegis/clients/cli/internal/formatter"
)

// Version подставляется при сборке:
//
//	go build -ldflags "-X aegis/clients/cli/internal/commands.Version=0.1.0" ./clients/cli/cmd/aegis-cli
var Version = "dev"

// Коды выхода — по соглашению Unix.
const (
	exitOK    = 0
	exitError = 1 // команда выполнилась с ошибкой
	exitUsage = 2 // неправильный вызов: неизвестная команда, плохие флаги
)

// usageError — ошибка в аргументах командной строки (код выхода 2).
type usageError struct{ msg string }

func (e usageError) Error() string { return e.msg }

func usagef(format string, args ...any) error {
	return usageError{fmt.Sprintf(format, args...)}
}

// app — общее состояние для всех команд: потоки ввода-вывода и настройки.
// Потоки передаём явно (а не пишем прямо в os.Stdout), чтобы в тестах
// подставить буферы и проверить вывод.
type app struct {
	stdin          io.Reader
	stdout, stderr io.Writer

	server, token string
	timeout       time.Duration
	format        formatter.Format

	client *api.Client // создаётся лениво: для `version` и `help` сервер не нужен
}

// command — описание подкоманды.
type command struct {
	name    string
	summary string
	run     func(ctx context.Context, a *app, args []string) error
}

// commands возвращает список команд верхнего уровня.
// Функция, а не глобальная переменная: иначе Go пожалуется на цикл
// инициализации (runHelp сам обращается к списку команд).
func commands() []command {
	return []command{
		{"vault", "manage secrets with TTL (Aegis Vault)", runVault},
		{"monitor", "containers, logs and system metrics (Aegis Monitor)", runMonitor},
		{"health", "check that the Aegis server is reachable", runHealth},
		{"version", "print the CLI version", runVersion},
		{"help", "show this help", runHelp},
	}
}

// Execute — точка входа, которую вызывает cmd/aegis-cli/main.go.
// Возвращает код выхода процесса.
func Execute() int {
	// Ctrl+C отменяет ctx: текущий HTTP-запрос прервётся аккуратно.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return Run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
}

// Run выполняет CLI с заданными аргументами (без имени программы).
func Run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	a := &app{stdin: stdin, stdout: stdout, stderr: stderr}

	fs := flag.NewFlagSet("aegis-cli", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&a.server, "server", envOr("AEGIS_SERVER", "http://localhost:8080"), "Core API address (env AEGIS_SERVER)")
	fs.StringVar(&a.token, "token", os.Getenv("AEGIS_TOKEN"), "API token (prefer env AEGIS_TOKEN: flags are visible in shell history and `ps`)")
	fs.DurationVar(&a.timeout, "timeout", 15*time.Second, "HTTP request timeout")
	output := fs.String("output", "table", "output format: table or json")
	fs.StringVar(output, "o", "table", "shorthand for --output")
	fs.Usage = func() { printUsage(stderr) }

	// Глобальные флаги стоят ДО имени команды: aegis-cli -o json vault list.
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}

	var err error
	if a.format, err = formatter.ParseFormat(*output); err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return exitUsage
	}

	rest := fs.Args()
	if len(rest) == 0 {
		printUsage(stderr)
		return exitUsage
	}

	name, cmdArgs := rest[0], rest[1:]
	for _, cmd := range commands() {
		if cmd.name == name {
			return a.exitCode(cmd.run(ctx, a, cmdArgs))
		}
	}
	fmt.Fprintf(stderr, "error: unknown command %q\n\n", name)
	printUsage(stderr)
	return exitUsage
}

// exitCode печатает ошибку и превращает её в код выхода.
func (a *app) exitCode(err error) int {
	var ue usageError
	switch {
	case err == nil:
		return exitOK
	case errors.Is(err, flag.ErrHelp):
		return exitOK // пользователь попросил -h у подкоманды
	case errors.As(err, &ue):
		fmt.Fprintln(a.stderr, "error:", err)
		return exitUsage
	default:
		fmt.Fprintln(a.stderr, "error:", err)
		return exitError
	}
}

// api возвращает HTTP-клиент, создавая его при первом обращении.
func (a *app) api() (*api.Client, error) {
	if a.client != nil {
		return a.client, nil
	}
	c, err := api.New(a.server, a.token, a.timeout)
	if err != nil {
		return nil, usageError{err.Error()}
	}
	if c.InsecureTransport() {
		fmt.Fprintln(a.stderr, "warning: sending API token over plain HTTP to a remote host; use https://")
	}
	a.client = c
	return c, nil
}

// print выводит v как JSON (при -o json) или вызывает table() для таблицы.
func (a *app) print(v any, table func() error) error {
	if a.format == formatter.JSON {
		return formatter.WriteJSON(a.stdout, v)
	}
	return table()
}

// newFlagSet создаёт набор флагов подкоманды с единым поведением.
func (a *app) newFlagSet(name, usage string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	fs.Usage = func() {
		fmt.Fprintf(a.stderr, "Usage: aegis-cli %s\n", usage)
		fs.PrintDefaults()
	}
	return fs
}

// parseArgs разбирает флаги подкоманды, разрешая им стоять в любом месте:
// и `vault put --ttl 1h name`, и `vault put name --ttl 1h`.
// Стандартный flag останавливается на первом позиционном аргументе,
// поэтому снимаем позиционные по одному и продолжаем разбор.
// Всё после "--" считается позиционным (так можно передать значение,
// начинающееся с дефиса).
func parseArgs(fs *flag.FlagSet, args []string) ([]string, error) {
	var positional []string
	for {
		// Ищем "--" сами: fs.Parse молча проглатывает его.
		if len(args) > 0 && args[0] == "--" {
			return append(positional, args[1:]...), nil
		}
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		args = fs.Args()
		if len(args) == 0 {
			return positional, nil
		}
		if args[0] == "--" {
			continue // следующая итерация вернёт всё после "--"
		}
		positional = append(positional, args[0])
		args = args[1:]
	}
}

func runHealth(ctx context.Context, a *app, args []string) error {
	fs := a.newFlagSet("health", "health")
	if _, err := parseArgs(fs, args); err != nil {
		return err
	}
	c, err := a.api()
	if err != nil {
		return err
	}
	h, err := c.Health(ctx)
	if err != nil {
		return err
	}
	return a.print(h, func() error {
		_, err := fmt.Fprintf(a.stdout, "server %s is %s (version %s)\n", a.server, h.Status, h.Version)
		return err
	})
}

func runVersion(_ context.Context, a *app, _ []string) error {
	_, err := fmt.Fprintf(a.stdout, "aegis-cli %s\n", Version)
	return err
}

func runHelp(_ context.Context, a *app, _ []string) error {
	printUsage(a.stdout)
	return nil
}

func printUsage(w io.Writer) {
	fmt.Fprint(w, `aegis-cli — command line client for the Aegis DevSecOps platform

Usage:
  aegis-cli [global flags] <command> [arguments]

Commands:
`)
	for _, c := range commands() {
		fmt.Fprintf(w, "  %-9s %s\n", c.name, c.summary)
	}
	fmt.Fprint(w, `
Global flags:
  --server URL      Core API address (env AEGIS_SERVER, default http://localhost:8080)
  --token TOKEN     API token (prefer env AEGIS_TOKEN)
  --timeout 15s     HTTP request timeout
  -o, --output FMT  output format: table (default) or json

Examples:
  echo -n 's3cr3t' | aegis-cli vault put db-password --ttl 30m
  aegis-cli vault get db-password
  aegis-cli -o json monitor ps --all
  aegis-cli monitor logs core-api --tail 50
`)
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
