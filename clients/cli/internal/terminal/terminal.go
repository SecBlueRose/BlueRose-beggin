// Package terminal читает секрет с клавиатуры так, чтобы его не было видно на экране.
//
// Когда вы печатаете, буквы на экран выводит не программа, а сам терминал.
// Это называется «эхо». Чтобы спрятать ввод, просим терминал выключить эхо,
// читаем строку и обязательно включаем его обратно.
//
// Как выключить эхо, зависит от системы. Go сам выбирает нужный файл при сборке:
//   - echo_windows.go — Windows;
//   - echo_other.go   — Linux, macOS и остальные;
//   - stty.go         — общая часть: программа stty (есть в Linux, macOS и Git Bash).
//
// Обычно для этого берут библиотеку golang.org/x/term, но в проекте
// только стандартная библиотека (ADR 0002).
package terminal

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

// ErrNotTerminal — ввод идёт не с клавиатуры, а из файла или другой программы.
// Прятать тут нечего: такой ввод на экране и так не появляется.
var ErrNotTerminal = errors.New("input is not a terminal")

// ReadHidden показывает подсказку и читает одну строку, не показывая её на экране.
// Читает не больше limit байт. Подсказку пишет в out (обычно это stderr, чтобы
// она не попала в файл при `aegis-cli ... > file`).
//
// Если спрятать ввод не удалось, возвращает ошибку и ничего не читает:
// показать секрет на экране хуже, чем отказаться работать.
func ReadHidden(ctx context.Context, in *os.File, out io.Writer, prompt string, limit int64) (string, error) {
	// Сначала выключаем эхо, потом показываем подсказку. Иначе самые быстрые
	// успели бы напечатать первые буквы ещё на виду.
	restore, err := hideEcho(in)
	if err != nil {
		return "", err
	}
	return readLine(ctx, io.LimitReader(in, limit), out, prompt, restore)
}

// readLine читает строку и в любом случае вызывает restore, который включает эхо.
// Отделена от ReadHidden, чтобы проверять её в тестах без настоящего терминала.
func readLine(ctx context.Context, in io.Reader, out io.Writer, prompt string, restore func() error) (string, error) {
	fmt.Fprint(out, prompt)

	type result struct {
		line string
		err  error
	}
	// Чтение с клавиатуры нельзя прервать, поэтому оно идёт в отдельной горутине,
	// а здесь ждём, что случится раньше: Enter или Ctrl+C (он отменяет ctx).
	// Место на 1 элемент в канале нужно, чтобы горутина не зависла, если её уже не ждут.
	done := make(chan result, 1)
	go func() {
		line, err := bufio.NewReader(in).ReadString('\n')
		done <- result{line, err}
	}()

	var res result
	select {
	case res = <-done:
		// Windows при Ctrl+C сначала обрывает ввод и лишь потом сообщает о самом
		// Ctrl+C. Ждём чуть-чуть, чтобы не принять отмену за пустой секрет.
		if errors.Is(res.err, io.EOF) {
			select {
			case <-ctx.Done():
			case <-time.After(200 * time.Millisecond):
			}
		}
	case <-ctx.Done():
	}

	// Без этого после выхода из программы терминал остался бы «немым»:
	// команды выполняются, а набранных букв не видно.
	restoreErr := restore()
	// Нажатый Enter тоже не показался, поэтому переводим строку сами.
	// Консоль Windows иногда делает это и без нас, тогда получится пустая строка.
	fmt.Fprintln(out)

	switch {
	case restoreErr != nil:
		return "", fmt.Errorf("turn terminal echo back on: %w", restoreErr)
	case ctx.Err() != nil:
		return "", errors.New("input cancelled")
	case res.err != nil && !errors.Is(res.err, io.EOF): // EOF — это Ctrl+D или Ctrl+Z
		return "", res.err
	}
	return strings.TrimRight(res.line, "\r\n"), nil
}
