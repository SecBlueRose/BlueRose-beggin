//go:build !windows

package terminal

import (
	"fmt"
	"os"
)

// hideEcho выключает эхо терминала f. Если f — не терминал, вернёт ErrNotTerminal.
func hideEcho(f *os.File) (restore func() error, err error) {
	st, err := f.Stat()
	// Терминал для системы — «символьное устройство», а файл и pipe — нет.
	if err != nil || st.Mode()&os.ModeCharDevice == 0 {
		return nil, ErrNotTerminal
	}
	// /dev/null — тоже символьное устройство, но клавиатуры за ним нет.
	if null, err := os.Stat(os.DevNull); err == nil && os.SameFile(st, null) {
		return nil, ErrNotTerminal
	}
	restore, err = sttyHideEcho(f)
	if err != nil {
		return nil, fmt.Errorf("cannot hide input: %w", err)
	}
	return restore, nil
}
