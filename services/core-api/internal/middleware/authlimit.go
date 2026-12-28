package middleware

import (
	"net/netip"
	"sync"
	"time"
)

// Настройки защиты от подбора токена. 10 попыток в минуту хватает человеку,
// который ошибся, но подбирать так случайный токен пришлось бы вечность.
const (
	maxAuthFailures = 10
	authBlockTime   = time.Minute

	// maxAuthClients ограничивает память: иначе атакующий со множеством
	// адресов мог бы бесконечно раздувать таблицу.
	maxAuthClients = 10_000
)

// authLimiter считает неверные токены отдельно для каждого клиента
// и на время блокирует тех, у кого их слишком много.
type authLimiter struct {
	mu      sync.Mutex
	clients map[string]authFailures
	now     func() time.Time // источник времени; в тестах подменяется
}

// authFailures — запись об одном клиенте.
type authFailures struct {
	count int
	until time.Time // когда запись забудется, а блокировка закончится
}

func newAuthLimiter() *authLimiter {
	return &authLimiter{clients: make(map[string]authFailures), now: time.Now}
}

// check учитывает попытку входа. tokenOK — подошёл ли токен.
// Возвращает, сколько ещё ждать: 0 означает «не заблокирован».
//
// Заблокированного не пускаем и с верным токеном. Иначе блокировка
// бесполезна: атакующий продолжал бы перебор и узнал бы верный токен
// по изменившемуся ответу.
//
// Проверка и подсчёт идут под одним мьютексом. Если их разделить, пачка
// одновременных запросов успела бы проскочить до того, как счётчик вырастет.
func (l *authLimiter) check(client string, tokenOK bool) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()

	record, known := l.clients[client]
	if known && !now.Before(record.until) {
		delete(l.clients, client) // срок вышел — начинаем с чистого листа
		record, known = authFailures{}, false
	}
	if record.count >= maxAuthFailures {
		// until не продлеваем: клиент, который просто повторяет запросы
		// (как наш дашборд), дождётся конца блокировки.
		return record.until.Sub(now)
	}

	// Верный токен счётчик НЕ обнуляет. За одним адресом могут быть и
	// атакующий, и обычный пользователь (общий роутер, Docker), и успешные
	// запросы второго давали бы первому новые попытки.
	if tokenOK {
		return 0
	}

	if !known && len(l.clients) >= maxAuthClients {
		l.forgetExpired(now)
		if len(l.clients) >= maxAuthClients {
			return 0 // таблица полна свежих записей: память важнее, не запоминаем
		}
	}
	l.clients[client] = authFailures{count: record.count + 1, until: now.Add(authBlockTime)}
	return 0
}

// forgetExpired удаляет записи, срок которых вышел. Вызывать под мьютексом.
func (l *authLimiter) forgetExpired(now time.Time) {
	for client, record := range l.clients {
		if !now.Before(record.until) {
			delete(l.clients, client)
		}
	}
}

// clientKey превращает адрес соединения ("1.2.3.4:5678") в ключ для подсчёта.
//
// Берём именно адрес соединения (r.RemoteAddr), а не заголовок X-Forwarded-For:
// заголовок клиент пишет сам и мог бы каждый раз представляться новым.
func clientKey(remoteAddr string) string {
	addrPort, err := netip.ParseAddrPort(remoteAddr)
	if err != nil {
		return remoteAddr // непонятный адрес — считаем по нему как есть
	}
	addr := addrPort.Addr().Unmap() // ::ffff:1.2.3.4 и 1.2.3.4 — один клиент
	if addr.Is4() {
		return addr.String()
	}
	// В IPv6 одному клиенту обычно выдают целую сеть /64, и он может менять
	// адрес на каждый запрос. Поэтому считаем всю сеть одним клиентом.
	prefix, err := addr.WithZone("").Prefix(64)
	if err != nil {
		return addr.String()
	}
	return prefix.String()
}
