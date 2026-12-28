// Точка входа дашборда Aegis: переключает разделы, спрашивает токен
// и следит за связью с сервером.

import { api, clearToken, events, getToken, isValidToken, setToken } from './api.js';
import { containersPanel } from './containers.js';
import { secretsPanel } from './secrets.js';
import { systemPanel } from './system.js';

const $ = (id) => document.getElementById(id);

// --- Разделы ---------------------------------------------------------------

// Имя раздела совпадает с адресом (#system) и id блока (panel-system).
// Значение — объект с методами show() и hide(): раздел сам решает, что
// загрузить при открытии и что остановить при закрытии.
const panels = {
  system: systemPanel,
  secrets: secretsPanel,
  containers: containersPanel,
};
let current = '';

// showPanel показывает раздел из адреса страницы и подсвечивает его в меню.
function showPanel() {
  const wanted = location.hash.slice(1); // "#secrets" → "secrets"
  const next = Object.hasOwn(panels, wanted) ? wanted : 'system';

  panels[current]?.hide(); // при первом запуске current пуст, закрывать нечего
  current = next;

  for (const name of Object.keys(panels)) {
    $(`panel-${name}`).hidden = name !== current;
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
  panels[current].show();
}

// Клик по меню меняет адрес, а браузер сообщает об этом событием hashchange.
window.addEventListener('hashchange', showPanel);

// --- Токен -----------------------------------------------------------------

const tokenDialog = $('token-dialog');
const tokenInput = $('token-input');
const tokenError = $('token-error');

function openTokenDialog() {
  if (tokenDialog.open) return;
  tokenInput.value = '';
  tokenError.textContent = '';
  $('token-forget').hidden = !getToken();
  tokenDialog.showModal();
}

$('token-button').addEventListener('click', openTokenDialog);
$('token-cancel').addEventListener('click', () => tokenDialog.close());

$('token-form').addEventListener('submit', async (event) => {
  event.preventDefault(); // без этого браузер перезагрузил бы страницу
  const token = tokenInput.value.trim();
  if (!isValidToken(token)) {
    tokenError.textContent = 'Токен может содержать только латинские буквы, цифры и знаки.';
    return;
  }

  // Проверяем токен настоящим запросом. Если не подошёл, возвращаем прежний.
  const previous = getToken();
  setToken(token);
  try {
    await api('/api/v1/system');
  } catch (error) {
    if (previous) setToken(previous);
    else clearToken();
    tokenError.textContent = error.message;
    return;
  }
  tokenDialog.close();
  showPanel(); // перечитываем открытый раздел уже с новым токеном
});

$('token-forget').addEventListener('click', () => {
  clearToken();
  tokenDialog.close();
  showPanel();
});

events.addEventListener('unauthorized', openTokenDialog);

// --- Строка состояния ------------------------------------------------------

function setConnection(online) {
  $('connection-dot').className = `dot ${online ? 'ok' : 'error'}`;
  $('connection-text').textContent = online ? 'Сервер на связи' : 'Нет связи с сервером';
}
events.addEventListener('online', () => setConnection(true));
events.addEventListener('offline', () => setConnection(false));

// /healthz не требует токена, поэтому связь видна ещё до входа.
async function checkHealth() {
  if (!document.hidden) { // вкладка в фоне — не тратим ресурсы
    try {
      const { version } = await api('/healthz');
      $('server-version').textContent = `Версия: ${version}`;
    } catch {
      // Индикатор уже переключило событие offline.
    }
  }
  setTimeout(checkHealth, 10_000);
}

showPanel();
checkHealth();
