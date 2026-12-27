// Команда aegis-cli — консольный клиент платформы Aegis.
//
// Здесь только точка входа: сами команды живут в internal/commands.
// Имя папки (aegis-cli) становится именем собранного бинарника.
//
// Запуск из корня репозитория:
//
//	go run ./clients/cli/cmd/aegis-cli help
package main

import (
	"os"

	"aegis/clients/cli/internal/commands"
)

func main() {
	os.Exit(commands.Execute())
}
