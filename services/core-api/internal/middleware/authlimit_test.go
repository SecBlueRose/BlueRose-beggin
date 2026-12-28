package middleware

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"
)

// newTestLimiter создаёт ограничитель с «поддельными часами»: двигая *clock,
// тест мгновенно проматывает время.
func newTestLimiter() (*authLimiter, *time.Time) {
	clock := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	l := newAuthLimiter()
	l.now = func() time.Time { return clock }
	return l, &clock
}

// fail делает n неверных попыток.
func fail(l *authLimiter, client string, n int) {
	for range n {
		l.check(client, false)
	}
}

func TestAuthLimiterBlocksAndReleases(t *testing.T) {
	l, clock := newTestLimiter()

	fail(l, "a", maxAuthFailures-1)
	if wait := l.check("a", true); wait != 0 {
		t.Fatalf("blocked too early: %v", wait)
	}
	fail(l, "a", 1) // последняя разрешённая ошибка

	if wait := l.check("a", true); wait != authBlockTime {
		t.Errorf("valid token while blocked: wait = %v, want %v", wait, authBlockTime)
	}
	if wait := l.check("b", true); wait != 0 {
		t.Errorf("other client is blocked too: %v", wait)
	}

	// Попытки во время блокировки её не продлевают.
	*clock = clock.Add(authBlockTime - time.Second)
	if wait := l.check("a", false); wait != time.Second {
		t.Errorf("wait = %v, want 1s", wait)
	}
	*clock = clock.Add(time.Second)
	if wait := l.check("a", true); wait != 0 {
		t.Errorf("still blocked after block time: %v", wait)
	}

	// После блокировки счёт начинается заново.
	fail(l, "a", maxAuthFailures-1)
	if wait := l.check("a", true); wait != 0 {
		t.Errorf("counter was not reset: %v", wait)
	}
}

// Успешные запросы обычного пользователя не дарят атакующему новых попыток.
func TestAuthLimiterSuccessDoesNotReset(t *testing.T) {
	l, _ := newTestLimiter()
	for range maxAuthFailures {
		l.check("shared", false)
		l.check("shared", true)
	}
	if l.check("shared", true) == 0 {
		t.Fatal("client must be blocked")
	}
}

func TestAuthLimiterMemoryIsBounded(t *testing.T) {
	l, clock := newTestLimiter()
	for i := range maxAuthClients + 100 {
		l.check(strconv.Itoa(i), false)
	}
	if len(l.clients) != maxAuthClients {
		t.Fatalf("clients = %d, want %d", len(l.clients), maxAuthClients)
	}
	// Когда старые записи истекли, место освобождается.
	*clock = clock.Add(authBlockTime)
	l.check("new", false)
	if len(l.clients) != 1 {
		t.Errorf("clients after cleanup = %d, want 1", len(l.clients))
	}
}

// Одновременные запросы не должны проскочить мимо счётчика.
// Запускать с флагом -race, чтобы детектор гонок проверил мьютекс.
func TestBearerAuthConcurrentGuessing(t *testing.T) {
	h := BearerAuth("s3cret")(okHandler)
	var mu sync.Mutex
	codes := map[int]int{}
	var wg sync.WaitGroup
	for range 100 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			code := request(h, "9.9.9.9:1000", "Bearer guess").Code
			mu.Lock()
			codes[code]++
			mu.Unlock()
		}()
	}
	wg.Wait()
	if codes[http.StatusUnauthorized] != maxAuthFailures || codes[http.StatusTooManyRequests] != 100-maxAuthFailures {
		t.Fatalf("codes = %v, want %d of 401 and the rest 429", codes, maxAuthFailures)
	}
}

// request отправляет запрос с указанного адреса.
func request(h http.Handler, remoteAddr, authorization string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/api/v1/secrets", nil)
	req.RemoteAddr = remoteAddr
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestBearerAuthBlocksGuessing(t *testing.T) {
	h := BearerAuth("s3cret")(okHandler)

	// Запросы без токена — это не подбор: так сайт узнаёт, что нужен вход.
	for range maxAuthFailures * 2 {
		request(h, "1.2.3.4:1000", "")
		request(h, "1.2.3.4:1000", "Bearer ")
	}
	if code := request(h, "1.2.3.4:1000", "Bearer s3cret").Code; code != http.StatusTeapot {
		t.Fatalf("requests without a token must not block, got %d", code)
	}

	for i := range maxAuthFailures {
		// Порт у каждого соединения свой, но клиент тот же.
		addr := "1.2.3.4:" + strconv.Itoa(2000+i)
		if code := request(h, addr, "Bearer guess").Code; code != http.StatusUnauthorized {
			t.Fatalf("guess %d: status = %d, want 401", i, code)
		}
	}
	rec := request(h, "1.2.3.4:3000", "Bearer s3cret")
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", rec.Code)
	}
	if seconds, err := strconv.Atoi(rec.Header().Get("Retry-After")); err != nil || seconds < 1 || seconds > 60 {
		t.Errorf("Retry-After = %q, want 1..60", rec.Header().Get("Retry-After"))
	}
	if code := request(h, "5.6.7.8:1000", "Bearer s3cret").Code; code != http.StatusTeapot {
		t.Errorf("other client: status = %d", code)
	}
}

func TestClientKey(t *testing.T) {
	tests := []struct{ addr, want string }{
		{"1.2.3.4:5678", "1.2.3.4"},
		{"[::ffff:1.2.3.4]:5678", "1.2.3.4"},
		{"[2001:db8:1:2:aaaa::1]:80", "2001:db8:1:2::/64"},
		{"[2001:db8:1:2:bbbb::2]:81", "2001:db8:1:2::/64"},
		{"[fe80::1%eth0]:80", "fe80::/64"},
		{"[::1]:80", "::/64"},
		{"garbage", "garbage"},
	}
	for _, tt := range tests {
		if got := clientKey(tt.addr); got != tt.want {
			t.Errorf("clientKey(%q) = %q, want %q", tt.addr, got, tt.want)
		}
	}
}
