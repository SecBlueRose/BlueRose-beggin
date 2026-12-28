// Общие помощники для отрисовки.

// el создаёт элемент страницы:
//   el('button', { className: 'button', onclick: save }, 'Сохранить')
//
// Текст вставляется как текст, а не как HTML. Имя контейнера или строка лога
// вида "<script>..." просто покажется на экране, а не выполнится (защита от XSS).
// Поэтому innerHTML в проекте не используем.
export function el(tag, props = {}, ...children) {
  const node = document.createElement(tag);
  Object.assign(node, props);
  node.append(...children);
  return node;
}

// showMessage выводит в блок сообщение вместо данных: «пусто», ошибку и т.п.
// Пустой заголовок прячет блок.
export function showMessage(box, title = '', text = '') {
  box.hidden = !title;
  box.replaceChildren(el('h3', {}, title), el('p', { className: 'muted' }, text));
}

// showError показывает ошибку запроса.
export function showError(box, error) {
  showMessage(box, 'Не удалось загрузить данные', error.message);
}

// formatBytes: 1536 → "1,5 КиБ".
export function formatBytes(bytes) {
  const units = ['Б', 'КиБ', 'МиБ', 'ГиБ', 'ТиБ'];
  let i = 0;
  while (bytes >= 1024 && i < units.length - 1) {
    bytes /= 1024;
    i++;
  }
  return `${bytes.toLocaleString('ru-RU', { maximumFractionDigits: 1 })} ${units[i]}`;
}

// formatDuration показывает две старшие единицы: 3725 → "1 ч 2 мин".
export function formatDuration(totalSeconds) {
  const s = Math.max(0, Math.floor(totalSeconds));
  const parts = [
    [Math.floor(s / 86400), 'д'],
    [Math.floor(s / 3600) % 24, 'ч'],
    [Math.floor(s / 60) % 60, 'мин'],
    [s % 60, 'с'],
  ];
  const first = parts.findIndex(([value]) => value > 0);
  if (first === -1) return '0 с';
  return parts
    .slice(first, first + 2)
    .filter(([value]) => value > 0)
    .map(([value, unit]) => `${value} ${unit}`)
    .join(' ');
}

// formatDate: "2026-12-28T06:28:40Z" → "28.12.2026, 11:28:40" (местное время).
export const formatDate = (iso) => new Date(iso).toLocaleString('ru-RU');

// confirmAction спрашивает подтверждение и возвращает true или false:
//   if (await confirmAction('Удалить?', 'Вернуть нельзя.', 'Удалить')) { ... }
//
// Ответ берём прямо из нажатия, а не из события close: оно приходит с задержкой,
// и если быстро открыть второе окно, его ответ достался бы первому вопросу.
export function confirmAction(title, text, okLabel) {
  const dialog = document.getElementById('confirm-dialog');
  const ok = document.getElementById('confirm-ok');
  document.getElementById('confirm-title').textContent = title;
  document.getElementById('confirm-text').textContent = text;
  ok.textContent = okLabel;

  return new Promise((resolve) => {
    const answer = (value) => {
      dialog.close();
      resolve(value);
    };
    // Присваивание через onclick заменяет обработчик прошлого вопроса.
    ok.onclick = () => answer(true);
    document.getElementById('confirm-cancel').onclick = () => answer(false);
    dialog.oncancel = () => resolve(false); // Esc: окно браузер закроет сам
    dialog.showModal();
  });
}
