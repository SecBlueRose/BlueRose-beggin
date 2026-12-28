package terminal

import (
	"context"
	"fmt"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// openPTY создаёт псевдотерминал — терминал без окна. У него два конца:
// screen играет роль человека (сюда «печатаем» и отсюда читаем экран),
// а tty достаётся программе и выглядит для неё как обычный терминал.
func openPTY(t *testing.T) (screen, tty *os.File) {
	t.Helper()
	screen, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatalf("open pseudo terminal: %v", err)
	}
	t.Cleanup(func() { screen.Close() })

	// Готовой функции в стандартной библиотеке нет: просим ядро напрямую
	// разблокировать второй конец и сказать его номер.
	var unlock, number int32
	raw, err := screen.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var errno syscall.Errno
	err = raw.Control(func(fd uintptr) {
		_, _, errno = syscall.Syscall(syscall.SYS_IOCTL, fd, syscall.TIOCSPTLCK, uintptr(unsafe.Pointer(&unlock)))
		if errno == 0 {
			_, _, errno = syscall.Syscall(syscall.SYS_IOCTL, fd, syscall.TIOCGPTN, uintptr(unsafe.Pointer(&number)))
		}
	})
	if err != nil || errno != 0 {
		t.Fatalf("set up pseudo terminal: %v, %v", err, errno)
	}

	tty, err = os.OpenFile(fmt.Sprintf("/dev/pts/%d", number), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tty.Close() })
	return screen, tty
}

// readUntil читает экран, пока на нём не появится text, и возвращает всё прочитанное.
func readUntil(t *testing.T, screen *os.File, text string) string {
	t.Helper()
	// Если текст не появится, тест упадёт через 10 секунд, а не зависнет.
	if err := screen.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var seen strings.Builder
	buf := make([]byte, 1024)
	for !strings.Contains(seen.String(), text) {
		n, err := screen.Read(buf)
		if err != nil {
			t.Fatalf("waiting for %q, screen shows %q: %v", text, seen.String(), err)
		}
		seen.Write(buf[:n])
	}
	return seen.String()
}

// typeText «печатает» на клавиатуре.
func typeText(t *testing.T, screen *os.File, text string) {
	t.Helper()
	if _, err := screen.WriteString(text); err != nil {
		t.Fatal(err)
	}
}

func TestReadHiddenOnRealTerminal(t *testing.T) {
	screen, tty := openPTY(t)

	// Проверяем сам тест: пока эхо включено, напечатанное должно быть видно.
	typeText(t, screen, "visible\n")
	readUntil(t, screen, "visible")
	if _, err := tty.Read(make([]byte, 100)); err != nil {
		t.Fatal(err)
	}

	type result struct {
		value string
		err   error
	}
	done := make(chan result, 1)
	go func() {
		value, err := ReadHidden(context.Background(), tty, tty, "Secret: ", 100)
		done <- result{value, err}
	}()
	readUntil(t, screen, "Secret: ")
	typeText(t, screen, "s3cr3t\n")

	got := <-done
	if got.err != nil || got.value != "s3cr3t" {
		t.Fatalf("got %q, %v; want s3cr3t", got.value, got.err)
	}

	// После ввода эхо снова работает, а секрет на экране так и не появился.
	typeText(t, screen, "after\n")
	if seen := readUntil(t, screen, "after"); strings.Contains(seen, "s3cr3t") {
		t.Errorf("secret is on the screen: %q", seen)
	}
}

func TestReadHiddenRestoresEchoOnCancel(t *testing.T) {
	screen, tty := openPTY(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)
	go func() {
		_, err := ReadHidden(ctx, tty, tty, "Secret: ", 100)
		done <- err
	}()
	readUntil(t, screen, "Secret: ")
	typeText(t, screen, "half-typed")
	time.Sleep(100 * time.Millisecond) // ядро передаёт буквы терминалу не мгновенно
	cancel()                           // то же самое делает Ctrl+C

	if err := <-done; err == nil {
		t.Fatal("cancelled input must return an error")
	}
	typeText(t, screen, "after\n")
	if seen := readUntil(t, screen, "after"); strings.Contains(seen, "half-typed") {
		t.Errorf("secret is on the screen: %q", seen)
	}
}
