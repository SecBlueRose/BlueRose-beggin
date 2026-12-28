// Запросы к Core API. Остальные файлы не вызывают fetch() напрямую:
// токен, таймаут и ошибки обрабатываются только здесь.

const TOKEN_KEY = 'aegis.token';
const TIMEOUT_MS = 20_000;

// sessionStorage живёт до закрытия вкладки. localStorage сохранил бы токен
// на диске навсегда, а это лишний риск на чужом компьютере.
export const getToken = () => sessionStorage.getItem(TOKEN_KEY) ?? '';
export const setToken = (token) => sessionStorage.setItem(TOKEN_KEY, token);
export const clearToken = () => sessionStorage.removeItem(TOKEN_KEY);

// В HTTP-заголовок можно поставить только печатные латинские символы.
export const isValidToken = (token) => /^[\x21-\x7e]+$/.test(token);

// events — «радио» приложения: api.js сообщает о событиях, app.js их слушает.
//   unauthorized — сервер не принял токен
//   online / offline — сервер ответил или не ответил
export const events = new EventTarget();
const emit = (name) => events.dispatchEvent(new Event(name));

// ApiError — ошибка с текстом, который можно показать пользователю.
// status — код HTTP-ответа, 0 означает «ответа не было».
export class ApiError extends Error {
  constructor(message, status) {
    super(message);
    this.status = status;
  }
}

// api отправляет запрос и возвращает разобранный JSON (или null, если ответ пустой).
//   await api('/api/v1/secrets')
//   await api('/api/v1/secrets/db', { method: 'PUT', body: { value: '...' } })
export async function api(path, { method = 'GET', body } = {}) {
  const headers = {};
  const token = getToken();
  if (token) headers.Authorization = `Bearer ${token}`;
  if (body !== undefined) headers['Content-Type'] = 'application/json';

  let response;
  let text;
  try {
    response = await fetch(path, {
      method,
      headers,
      body: body === undefined ? undefined : JSON.stringify(body),
      signal: AbortSignal.timeout(TIMEOUT_MS), // не ждём вечно
    });
    text = await response.text();
  } catch {
    // fetch бросает ошибку, только если ответа нет совсем.
    // Ответы 404 или 500 для него не ошибка, их проверяем ниже.
    emit('offline');
    throw new ApiError('Сервер недоступен. Проверьте, что он запущен.', 0);
  }
  emit('online');

  let data = null;
  try {
    data = text ? JSON.parse(text) : null;
  } catch {
    // Не JSON, например страница ошибки прокси. Ниже покажем общий текст.
  }
  if (response.ok) return data;

  if (response.status === 401) {
    emit('unauthorized');
    throw new ApiError(token ? 'Неверный токен.' : 'Нужен токен доступа.', 401);
  }
  if (response.status === 429) { // слишком много неверных токенов подряд
    const seconds = response.headers.get('Retry-After') ?? '60';
    // \u00a0 — неразрывный пробел: «с.» не оторвётся от числа при переносе строки.
    throw new ApiError(`Слишком много неверных попыток входа. Попробуйте через ${seconds}\u00a0с.`, 429);
  }
  throw new ApiError(data?.error ?? `Ошибка сервера (код ${response.status}).`, response.status);
}
