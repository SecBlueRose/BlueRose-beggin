// Раздел «Секреты» (Aegis Vault): список, добавление, просмотр, удаление.

import { api } from './api.js';
import { confirmAction, el, formatDate, formatDuration, showError, showMessage } from './ui.js';

const $ = (id) => document.getElementById(id);
const message = $('secrets-message');
const table = $('secrets-table');
const actionError = $('secrets-error');
const form = $('secret-form');
const valueInput = $('secret-value');

let session = 0;  // номер показа: см. пояснение в system.js
let ticker = 0;   // таймер обратного отсчёта
let loadedAt = 0; // когда список загружен последний раз
let secrets = []; // последний загруженный список (без значений)

const secretUrl = (name) => `/api/v1/secrets/${encodeURIComponent(name)}`;

// --- Список ----------------------------------------------------------------

async function load() {
  const mySession = session;
  loadedAt = Date.now();
  try {
    const data = await api('/api/v1/secrets');
    if (mySession !== session) return;
    secrets = data.secrets ?? [];
    table.tBodies[0].replaceChildren(...secrets.map(createRow));
    table.hidden = secrets.length === 0;
    if (secrets.length === 0) {
      showMessage(message, 'Секретов пока нет', 'Нажмите «Добавить», чтобы сохранить первый.');
    } else {
      showMessage(message);
    }
    tick();
  } catch (error) {
    if (mySession !== session) return;
    secrets = [];
    table.hidden = true;
    showError(message, error);
  }
}

function createRow(secret) {
  // Подписи кнопок одинаковые во всех строках, поэтому для программ чтения
  // с экрана добавляем имя секрета через ariaLabel.
  const showButton = el('button', { type: 'button', className: 'button small', ariaLabel: `Показать ${secret.name}` }, 'Показать');
  const deleteButton = el('button', { type: 'button', className: 'button small danger', ariaLabel: `Удалить ${secret.name}` }, 'Удалить');
  const actions = el('td', { className: 'actions' }, showButton, ' ', deleteButton);

  const row = el('tr', {},
    el('td', { className: 'code name' }, secret.name),
    el('td', { className: 'optional' }, formatDate(secret.created_at)),
    el('td', { className: 'ttl' }),
    actions,
  );
  showButton.addEventListener('click', () => toggleValue(secret.name, row, showButton));
  deleteButton.addEventListener('click', () => remove(secret.name));
  return row;
}

// tick раз в секунду обновляет столбец «Истекает через».
function tick() {
  const now = Date.now();
  let expired = false;
  table.querySelectorAll('.ttl').forEach((cell, i) => {
    const left = (Date.parse(secrets[i].expires_at) - now) / 1000;
    cell.textContent = left > 0 ? formatDuration(Math.ceil(left)) : 'истёк';
    if (left <= 0) expired = true;
  });
  // Истёкший секрет сервер уже удалил, перечитываем список. Не чаще раза в
  // 5 секунд: если часы компьютера спешат, запросы шли бы каждую секунду.
  if (expired && now - loadedAt > 5000) load();
}

// --- Просмотр и удаление ---------------------------------------------------

// toggleValue показывает значение отдельной строкой под секретом или убирает её.
// Значение запрашиваем только по нажатию: в общем списке сервер его не отдаёт.
async function toggleValue(name, row, button) {
  actionError.textContent = '';
  const opened = row.nextElementSibling;
  if (opened?.classList.contains('value-row')) {
    opened.remove();
    button.textContent = 'Показать';
    button.ariaLabel = `Показать ${name}`;
    return;
  }

  button.disabled = true; // защита от двойного нажатия
  try {
    const { value } = await api(secretUrl(name));
    if (!row.isConnected) return; // пока ждали ответ, список перерисовали
    row.after(el('tr', { className: 'value-row' },
      el('td', { colSpan: row.cells.length }, el('pre', { className: 'secret-value' }, value))));
    button.textContent = 'Скрыть';
    button.ariaLabel = `Скрыть ${name}`;
  } catch (error) {
    actionError.textContent = error.message;
  } finally {
    button.disabled = false;
  }
}

async function remove(name) {
  actionError.textContent = '';
  const ok = await confirmAction(`Удалить секрет «${name}»?`, 'Вернуть его будет нельзя.', 'Удалить');
  if (!ok) return;
  try {
    await api(secretUrl(name), { method: 'DELETE' });
  } catch (error) {
    actionError.textContent = error.message;
  }
  load();
}

// --- Добавление ------------------------------------------------------------

function closeForm() {
  form.reset(); // стираем введённый секрет со страницы
  valueInput.classList.add('masked');
  $('secret-form-error').textContent = '';
  form.hidden = true;
}

$('secret-add').addEventListener('click', () => {
  form.hidden = false;
  $('secret-name').focus();
});
$('secret-cancel').addEventListener('click', closeForm);
$('secrets-refresh').addEventListener('click', load);
$('secret-reveal').addEventListener('change', (event) => {
  valueInput.classList.toggle('masked', !event.target.checked);
});

form.addEventListener('submit', async (event) => {
  event.preventDefault();
  const formError = $('secret-form-error');
  formError.textContent = '';

  const name = $('secret-name').value;
  // "." и ".." в адресе означают папки, и запрос ушёл бы не туда.
  if (name === '.' || name === '..') {
    formError.textContent = 'Такое имя использовать нельзя.';
    return;
  }
  // Сервер молча заменяет секрет с тем же именем, поэтому спрашиваем заранее.
  if (secrets.some((secret) => secret.name === name)) {
    const ok = await confirmAction(`Заменить секрет «${name}»?`, 'Он уже есть. Старое значение пропадёт.', 'Заменить');
    if (!ok) return;
  }

  const button = $('secret-save');
  button.disabled = true;
  try {
    const ttl = $('secret-ttl').value;
    await api(secretUrl(name), {
      method: 'PUT',
      body: { value: valueInput.value, ...(ttl && { ttl }) }, // пустой ttl не отправляем
    });
    closeForm();
    load();
  } catch (error) {
    formError.textContent = error.message;
  } finally {
    button.disabled = false;
  }
});

export const secretsPanel = {
  show() {
    session++;
    load();
    ticker = setInterval(tick, 1000);
  },
  // При уходе из раздела убираем со страницы все открытые значения.
  hide() {
    session++;
    clearInterval(ticker);
    closeForm();
    actionError.textContent = '';
    secrets = [];
    table.tBodies[0].replaceChildren();
    table.hidden = true;
  },
};
