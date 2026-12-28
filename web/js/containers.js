// Раздел «Контейнеры» (Aegis Monitor): список контейнеров Docker и их логи.

import { api } from './api.js';
import { el, showError, showMessage } from './ui.js';

const $ = (id) => document.getElementById(id);
const message = $('containers-message');
const table = $('containers-table');
const showAll = $('containers-all');
const logs = $('logs');
const logsOutput = $('logs-output');
const logsError = $('logs-error');

// Номера запросов: если отправлен новый, ответ на старый игнорируем.
// Иначе медленный ответ мог бы затереть более свежий.
let listRequest = 0;
let logsRequest = 0;
let selected = null; // контейнер, чьи логи открыты

// Состояния Docker: [цвет точки, подпись].
const STATES = {
  running: ['ok', 'Работает'],
  paused: ['warn', 'На паузе'],
  restarting: ['warn', 'Перезапускается'],
  created: ['', 'Создан'],
  removing: ['warn', 'Удаляется'],
  exited: ['', 'Остановлен'],
  dead: ['error', 'Сбой'],
};

function describeState({ state, status }) {
  // Docker пишет код выхода в статусе: "Exited (1) 3 minutes ago".
  // Ноль — программа завершилась нормально, всё остальное — ошибка.
  if (state === 'exited' && /^Exited \((?!0\))/.test(status)) return ['error', 'Ошибка'];
  return STATES[state] ?? ['', state];
}

// --- Список ----------------------------------------------------------------

async function load() {
  const request = ++listRequest;
  try {
    const data = await api(`/api/v1/containers?all=${showAll.checked}`);
    if (request !== listRequest) return;
    const containers = data.containers ?? [];
    table.tBodies[0].replaceChildren(...containers.map(createRow));
    table.hidden = containers.length === 0;
    if (containers.length > 0) {
      showMessage(message);
    } else if (showAll.checked) {
      showMessage(message, 'Контейнеров нет', 'Запустите что-нибудь в Docker и нажмите «Обновить».');
    } else {
      showMessage(message, 'Нет работающих контейнеров', 'Остановленные можно увидеть, включив «Показать остановленные».');
    }
  } catch (error) {
    if (request !== listRequest) return;
    table.hidden = true;
    closeLogs();
    if (error.status === 503) { // сервер работает, но не достучался до Docker
      showMessage(message, 'Docker недоступен',
        'Проверьте, что Docker запущен, а сервер работает в контейнере (docker compose up). Остальные разделы доступны.');
    } else {
      showError(message, error);
    }
  }
}

function createRow(container) {
  const [color, label] = describeState(container);
  const button = el('button', { type: 'button', className: 'button small', ariaLabel: `Логи ${container.name}` }, 'Логи');
  button.addEventListener('click', () => openLogs(container));

  return el('tr', {},
    el('td', { className: 'code name' }, container.name),
    el('td', { className: 'code name optional' }, container.image),
    el('td', {}, el('span', { className: `dot ${color}` }), label),
    el('td', { className: 'muted optional' }, container.status),
    el('td', { className: 'actions' }, button),
  );
}

// --- Логи ------------------------------------------------------------------

function openLogs(container) {
  selected = container;
  $('logs-title').textContent = `Логи: ${container.name}`;
  logsOutput.replaceChildren(); // не показываем логи прошлого контейнера
  logs.hidden = false;
  loadLogs();
}

function closeLogs() {
  logsRequest++; // ответ, который ещё в пути, уже не нужен
  selected = null;
  logs.hidden = true;
  logsOutput.replaceChildren();
}

async function loadLogs() {
  const request = ++logsRequest;
  logsError.textContent = '';
  try {
    const id = encodeURIComponent(selected.id);
    const data = await api(`/api/v1/containers/${id}/logs?tail=${$('logs-tail').value}`);
    if (request !== logsRequest) return;
    const lines = data.lines ?? [];
    logsOutput.replaceChildren(...lines.map(({ stream, text }) =>
      el('span', { className: stream === 'stderr' ? 'log-line stderr' : 'log-line' }, `${text}\n`)));
    if (lines.length === 0) logsOutput.textContent = 'Логов пока нет.';
    logs.scrollIntoView({ block: 'nearest' });
    logsOutput.scrollTop = logsOutput.scrollHeight; // свежие строки внизу
  } catch (error) {
    if (request !== logsRequest) return;
    logsError.textContent = error.message;
  }
}

showAll.addEventListener('change', load);
$('containers-refresh').addEventListener('click', load);
$('logs-refresh').addEventListener('click', loadLogs);
$('logs-tail').addEventListener('change', loadLogs);
$('logs-close').addEventListener('click', closeLogs);

export const containersPanel = {
  show: load,
  hide() {
    listRequest++;
    closeLogs();
  },
};
