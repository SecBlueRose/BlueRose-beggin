package handler

import (
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// webCSP — Content-Security-Policy для страниц дашборда: список того, что
// браузеру разрешено загружать. Это защита от XSS: даже если злоумышленник
// вставит в страницу свой <script>, браузер его не выполнит.
//
// 'self' — только файлы с нашего же сервера. Поэтому в HTML нельзя писать
// код внутри <script>...</script> и стили в атрибуте style="...".
var webCSP = strings.Join([]string{
	"default-src 'none'",     // всё, что не перечислено ниже, запрещено
	"script-src 'self'",      // файлы .js
	"style-src 'self'",       // файлы .css
	"img-src 'self'",         // картинки и иконка вкладки
	"connect-src 'self'",     // запросы fetch() к нашему API
	"base-uri 'none'",        // нельзя подменить базовый адрес ссылок
	"form-action 'none'",     // формы отправляет только наш JS через fetch()
	"frame-ancestors 'none'", // страницу нельзя встроить в чужой сайт
}, "; ")

// webHandler отдаёт файлы веб-дашборда (HTML, CSS, JS) из папки dir.
//
// Токен здесь не нужен: в самих файлах нет секретов, а данные страница
// запрашивает у /api/, где токен проверяется.
func webHandler(dir string) http.Handler {
	// http.FileServer сам находит файл по адресу, ставит Content-Type
	// и для адреса "/" отдаёт index.html. http.Dir не выпускает за пределы
	// папки: адрес вида /../go.mod не сработает.
	files := http.FileServer(noListing{http.Dir(dir)})

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Файлы можно только читать. HEAD — это GET без тела ответа.
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		// middleware.SecurityHeaders уже поставил строгий CSP для API
		// («запрещено всё»). Для файлов сайта заменяем его на свой.
		w.Header().Set("Content-Security-Policy", webCSP)
		files.ServeHTTP(w, r)
	})
}

// noListing — обёртка над папкой, которая запрещает просмотр списка файлов.
//
// Если в папке нет index.html, http.FileServer показывает всё её содержимое.
// Посторонним это видеть незачем, поэтому такая папка «не существует» (404).
type noListing struct {
	files http.FileSystem
}

// Open вызывает http.FileServer, когда ему нужен файл или папка.
func (n noListing) Open(name string) (http.File, error) {
	file, err := n.files.Open(name)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, err
	}
	if !info.IsDir() {
		return file, nil // обычный файл отдаём как есть
	}

	// Это папка: разрешаем её, только если внутри есть index.html.
	// path (а не filepath) — потому что в адресах всегда "/", даже в Windows.
	index, err := n.files.Open(path.Join(name, "index.html"))
	if err != nil {
		file.Close()
		return nil, fs.ErrNotExist
	}
	index.Close()
	return file, nil
}
