package handler

import (
	"io/fs"
	"net/http"
	"path"
)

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
