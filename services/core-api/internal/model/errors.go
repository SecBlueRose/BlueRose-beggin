package model

import "errors"

// Ошибки предметной области. Слои service и repository оборачивают их
// через fmt.Errorf("%w: подробности", model.ErrX), а handler проверяет
// errors.Is(err, model.ErrX) и выбирает HTTP-статус. Так слой service
// ничего не знает про HTTP, но handler всё равно понимает, что случилось.
var (
	// ErrNotFound — объект не найден (или секрет уже истёк). HTTP 404.
	ErrNotFound = errors.New("not found")

	// ErrInvalidArgument — клиент прислал некорректные данные. HTTP 400.
	ErrInvalidArgument = errors.New("invalid argument")

	// ErrUnavailable — внешняя зависимость (например, Docker) недоступна. HTTP 503.
	ErrUnavailable = errors.New("service unavailable")
)
