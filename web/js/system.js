// Раздел «Система»: метрики сервера с автообновлением.

import { api } from './api.js';
import { formatBytes, formatDate, formatDuration, showError, showMessage } from './ui.js';

const REFRESH_MS = 3000;

const message = document.getElementById('system-message');
const content = document.getElementById('system-content');

let timer = 0;
// Номер показа. Ответ может прийти, когда раздел уже закрыли или открыли
// заново. Если номер изменился, такой ответ устарел и мы его пропускаем.
let session = 0;

// render раскладывает ответ сервера по полям: <dd data-field="hostname"> и т.д.
function render(info) {
  const values = {
    version: info.version,
    hostname: info.hostname,
    platform: `${info.os} / ${info.arch}`,
    cpus: info.cpus,
    started: formatDate(info.started_at),
    uptime: formatDuration(info.uptime_seconds),
    goroutines: info.goroutines,
    memAlloc: formatBytes(info.mem_alloc_bytes),
    memSys: formatBytes(info.mem_sys_bytes),
    docker: info.docker_ok ? 'Доступен' : 'Недоступен',
  };
  for (const [field, value] of Object.entries(values)) {
    content.querySelector(`[data-field="${field}"]`).textContent = value;
  }
  document.getElementById('system-docker-dot').className = `dot ${info.docker_ok ? 'ok' : 'warn'}`;
}

async function refresh(mySession) {
  if (!document.hidden) { // вкладка в фоне — сервер не беспокоим
    try {
      const info = await api('/api/v1/system');
      if (mySession !== session) return;
      render(info);
      showMessage(message); // без заголовка — спрятать сообщение
      content.hidden = false;
    } catch (error) {
      if (mySession !== session) return;
      content.hidden = true;
      showError(message, error);
      if (error.status === 401) return; // без токена повторять бессмысленно
    }
  }
  // setTimeout после ответа, а не setInterval: если сервер отвечает медленно,
  // запросы не накапливаются друг на друге.
  timer = setTimeout(refresh, REFRESH_MS, mySession);
}

export const systemPanel = {
  show() {
    session++;
    refresh(session);
  },
  hide() {
    session++;
    clearTimeout(timer);
  },
};
