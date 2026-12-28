// Точка входа дашборда Aegis: переключает разделы.

// Имена разделов совпадают с адресами (#system) и id блоков (panel-system).
const panels = ['system', 'secrets', 'containers'];

// showPanel показывает раздел из адреса страницы и подсвечивает его в меню.
function showPanel() {
  const wanted = location.hash.slice(1); // "#secrets" → "secrets"
  const current = panels.includes(wanted) ? wanted : panels[0];

  for (const name of panels) {
    document.getElementById(`panel-${name}`).hidden = name !== current;
  }
  for (const link of document.querySelectorAll('.nav-item')) {
    // aria-current сообщает программам чтения с экрана, где мы находимся,
    // и по нему же CSS рисует подсветку.
    if (link.hash === `#${current}`) {
      link.setAttribute('aria-current', 'page');
    } else {
      link.removeAttribute('aria-current');
    }
  }
}

// Клик по меню меняет адрес, а браузер сообщает об этом событием hashchange.
window.addEventListener('hashchange', showPanel);
showPanel();
