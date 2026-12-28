package terminal

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// sttyHideEcho выключает эхо программой stty и возвращает функцию,
// которая вернёт терминал в прежнее состояние.
func sttyHideEcho(f *os.File) (restore func() error, err error) {
	// stty -g печатает все настройки терминала одной строкой. Её запоминаем,
	// чтобы вернуть всё как было, даже если эхо выключили ещё до нас.
	saved, err := stty(f, "-g")
	if err != nil {
		return nil, err
	}
	if _, err := stty(f, "-echo"); err != nil {
		return nil, err
	}
	return func() error {
		// Ctrl+C получают все программы в терминале, и наш stty тоже. Если нажать
		// его два раза подряд, второй оборвёт восстановление, поэтому повторяем.
		var err error
		for range 3 {
			if _, err = stty(f, saved); err == nil {
				return nil
			}
		}
		return err
	}, nil
}

// stty запускает программу stty для терминала f и возвращает её вывод.
func stty(f *os.File, args ...string) (string, error) {
	cmd := exec.Command("stty", args...)
	cmd.Stdin = f // stty меняет тот терминал, который подключён к её вводу
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("stty: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}
