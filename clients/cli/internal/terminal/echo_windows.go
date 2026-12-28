package terminal

import (
	"fmt"
	"os"
	"syscall"
)

// Настройки консоли Windows — это число, где каждый бит включает свою функцию.
// Документация: https://learn.microsoft.com/windows/console/setconsolemode
const (
	enableProcessedInput = 0x0001 // Ctrl+C прерывает программу, а не вводится как символ
	enableLineInput      = 0x0002 // ввод отдаётся программе целой строкой, после Enter
	enableEchoInput      = 0x0004 // печатать введённое на экране
)

// Функции SetConsoleMode в стандартной библиотеке Go нет, поэтому берём её
// прямо из kernel32.dll. Эта библиотека есть в любой Windows и уже загружена.
var setConsoleMode = syscall.NewLazyDLL("kernel32.dll").NewProc("SetConsoleMode")

// hideEcho выключает эхо терминала f. Если f — не терминал, вернёт ErrNotTerminal.
func hideEcho(f *os.File) (restore func() error, err error) {
	console := syscall.Handle(f.Fd())
	var saved uint32
	if syscall.GetConsoleMode(console, &saved) != nil {
		// Это не консоль Windows. Но окно Git Bash для обычных программ выглядит
		// как pipe, хотя за ним клавиатура. Внутри него есть своя stty, она разберётся.
		if os.Getenv("MSYSTEM") != "" { // эту переменную задаёт Git Bash
			if restore, err := sttyHideEcho(f); err == nil {
				return restore, nil
			}
		}
		return nil, ErrNotTerminal
	}

	// &^ выключает бит, | включает.
	hidden := saved&^enableEchoInput | enableLineInput | enableProcessedInput
	if err := setMode(console, hidden); err != nil {
		return nil, fmt.Errorf("cannot hide input: %w", err)
	}
	return func() error { return setMode(console, saved) }, nil
}

func setMode(console syscall.Handle, mode uint32) error {
	// Функции Windows сообщают об ошибке нулём, а причина лежит в err.
	if ok, _, err := setConsoleMode.Call(uintptr(console), uintptr(mode)); ok == 0 {
		return err
	}
	return nil
}
