package terminal

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReadLine(t *testing.T) {
	tests := map[string]struct{ input, want string }{
		"enter in Linux":    {"s3cr3t\n", "s3cr3t"},
		"enter in Windows":  {"s3cr3t\r\n", "s3cr3t"},
		"only first line":   {"one\ntwo\n", "one"},
		"Ctrl+D after text": {"s3cr3t", "s3cr3t"},
		"spaces are kept":   {" пароль с пробелом \n", " пароль с пробелом "},
		"empty":             {"\n", ""},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			var screen bytes.Buffer
			restored := 0
			got, err := readLine(context.Background(), strings.NewReader(tt.input), &screen, "Secret: ",
				func() error { restored++; return nil })
			if err != nil || got != tt.want {
				t.Fatalf("got %q, %v; want %q", got, err, tt.want)
			}
			if screen.String() != "Secret: \n" {
				t.Errorf("screen shows %q, want only the prompt", screen.String())
			}
			if restored != 1 {
				t.Errorf("echo restored %d times, want 1", restored)
			}
		})
	}
}

// Ctrl+C во время ввода: ждать Enter нельзя, а эхо нужно вернуть.
func TestReadLineCancelled(t *testing.T) {
	in, keyboard := io.Pipe() // никто ничего не печатает, чтение ждёт вечно
	defer keyboard.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	restored := false
	_, err := readLine(ctx, in, io.Discard, "", func() error { restored = true; return nil })
	if err == nil || !restored {
		t.Fatalf("err = %v, restored = %v; want an error and restored echo", err, restored)
	}
}

// Windows при Ctrl+C сначала завершает ввод, а ctx отменяется чуть позже.
func TestReadLineCancelledAfterEOF(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	time.AfterFunc(20*time.Millisecond, cancel)

	got, err := readLine(ctx, strings.NewReader("half"), io.Discard, "", func() error { return nil })
	if err == nil || got != "" {
		t.Fatalf("got %q, %v; want an error and no value", got, err)
	}
}

func TestReadLineReportsErrors(t *testing.T) {
	broken := errors.New("broken")
	ok := func() error { return nil }
	fail := func() error { return broken }

	// Терминал остался «немым» — об этом нельзя промолчать.
	if _, err := readLine(context.Background(), strings.NewReader("x\n"), io.Discard, "", fail); !errors.Is(err, broken) {
		t.Errorf("restore failed, but err = %v", err)
	}
	in, keyboard := io.Pipe()
	keyboard.CloseWithError(broken)
	if _, err := readLine(context.Background(), in, io.Discard, "", ok); !errors.Is(err, broken) {
		t.Errorf("read failed, but err = %v", err)
	}
}

// Файл, pipe и /dev/null — не терминал. Ввод должен остаться нетронутым:
// после ErrNotTerminal его целиком прочитает сама команда.
func TestReadHiddenNotTerminal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(path, []byte("from file"), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	pipe, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer pipe.Close()
	if _, err := writer.WriteString("from pipe"); err != nil {
		t.Fatal(err)
	}
	writer.Close()

	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()

	for want, in := range map[string]*os.File{"from file": file, "from pipe": pipe, "": null} {
		var screen bytes.Buffer
		if _, err := ReadHidden(context.Background(), in, &screen, "Secret: ", 100); !errors.Is(err, ErrNotTerminal) {
			t.Errorf("%q: err = %v, want ErrNotTerminal", want, err)
		}
		if screen.Len() != 0 {
			t.Errorf("%q: prompt was shown: %q", want, screen.String())
		}
		if rest, _ := io.ReadAll(in); string(rest) != want {
			t.Errorf("input after ReadHidden = %q, want %q", rest, want)
		}
	}
}
