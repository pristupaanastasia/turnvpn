import './style.css';

// The Go controller is exposed on the Wails runtime global; calling it this way
// (rather than importing generated bindings) stays correct across rebuilds.
const App = () => window.go.main.App;

let cfg = {};
let view = 'home';
let connecting = false;
let lastError = '';
let exitCountry = '';

const MODES = [
  { id: 'direct', label: 'Прямой' },
  { id: 'call', label: 'Через звонок' },
];

async function boot() {
  try { cfg = await App().GetConfig(); } catch (_) { cfg = { mode: 'direct' }; }
  render();
  pollStatus();
  setInterval(pollStatus, 1500);
}

let status = { running: false };
async function pollStatus() {
  if (connecting) return;
  try {
    const s = await App().Status();
    const changed = s.running !== status.running || s.iface !== status.iface;
    status = s;
    if (!s.running) exitCountry = '';
    if (view === 'home' && changed) render();
    // Resolve the exit country once the tunnel is up.
    if (s.running && !exitCountry) {
      App().ExitCountry().then((c) => {
        if (c && status.running) { exitCountry = c; if (view === 'home') render(); }
      }).catch(() => {});
    }
  } catch (_) {}
}

function render() {
  document.querySelector('#app').innerHTML = view === 'home' ? home() : settings();
  if (view === 'home') wireHome(); else wireSettings();
}

/* ---------------- Home ---------------- */

function home() {
  const on = status.running;
  const dialClass = connecting ? 'connecting' : (on ? 'on' : 'off');
  const dialText = connecting ? 'Подключение…' : (on ? 'Отключить' : 'Подключить');
  let line;
  if (connecting) line = '<span class="status-line">Устанавливаю туннель…</span>';
  else if (on) line = `<span class="status-line on">Подключено · <b>${esc(status.iface || '')}</b>${exitCountry ? ' · через ' + esc(exitCountry) : ''}</span>`;
  else line = '<span class="status-line">Отключено</span>';

  const seg = MODES.map(m =>
    `<button data-mode="${m.id}" class="${cfg.mode === m.id ? 'active' : ''}" ${on || connecting ? 'disabled' : ''}>${m.label}</button>`
  ).join('');

  return `
    <div class="screen">
      <header>
        <div class="title">Holub<span>VPN</span></div>
        <button class="iconbtn" id="gear" ${connecting ? 'disabled' : ''}>⚙</button>
      </header>
      <div class="segmented">${seg}</div>
      <div class="dial-wrap">
        <div class="dial ${dialClass}" id="dial">${dialText}<small>${modeLabel(cfg.mode)}</small></div>
      </div>
      ${line}
      <div class="error">${esc(lastError)}</div>
    </div>`;
}

function wireHome() {
  const gear = document.getElementById('gear');
  if (gear) gear.onclick = () => { view = 'settings'; lastError = ''; render(); };
  document.querySelectorAll('.segmented button').forEach(b => {
    b.onclick = () => { cfg.mode = b.dataset.mode; App().SaveConfig(cfg).catch(() => {}); render(); };
  });
  const dial = document.getElementById('dial');
  if (dial) dial.onclick = toggleConnect;
}

async function toggleConnect() {
  if (connecting) return;
  lastError = '';
  if (status.running) {
    connecting = true; render();
    try { await App().Disconnect(); } catch (e) { lastError = errText(e); }
    connecting = false; await pollStatus(); render();
    return;
  }
  connecting = true; render();
  try {
    await App().Connect(cfg.mode || 'direct');
  } catch (e) {
    lastError = errText(e);
  }
  connecting = false;
  await pollStatus();
  render();
}

/* ---------------- Settings ---------------- */

function settings() {
  const f = (key, label, opts = {}) =>
    `<div class="field"><label>${label}</label>
      <input id="f_${key}" type="${opts.type || 'text'}" value="${esc(cfg[key] ?? '')}"
       class="${opts.mono ? 'mono' : ''}" ${opts.ro ? 'readonly' : ''} placeholder="${esc(opts.ph || '')}" /></div>`;

  return `
    <div class="screen">
      <header>
        <div class="title">Настройки</div>
        <button class="iconbtn" id="back">←</button>
      </header>
      <div class="sub">задаётся один раз</div>
      <div class="scroll">
        <label class="chk"><input type="checkbox" id="f_split_ru" ${cfg.split_ru ? 'checked' : ''}/>
          <span>Российские сервисы напрямую (мимо VPN)</span></label>
        <div class="chk-hint">Весь трафик к российским IP (по гео-базе RU) + твои домены идут мимо туннеля. Гео-список обновляется автоматически; свои домены — в desktop/ru-direct.txt.</div>

        <div class="section-label">Прямой режим</div>
        ${f('endpoint', 'VPS WireGuard endpoint (host:port)', { ph: '203.0.113.9:51820' })}

        <div class="section-label">Ключи</div>
        ${f('wg_pub', 'Публичный ключ устройства (добавь в peers сервера)', { mono: true, ro: true })}
        <button class="btn ghost small" id="gen">Сгенерировать ключ устройства</button>
        <button class="btn ghost small" id="copy" style="margin-left:8px">Скопировать</button>
        <div style="height:11px"></div>
        ${f('wg_server_pub', 'Публичный ключ сервера (hex)', { mono: true })}
        <div class="row">
          ${f('wg_addr', 'Адрес в туннеле (CIDR)', { ph: '10.6.0.2/32' })}
          ${f('mtu', 'MTU', { type: 'number' })}
        </div>

        <div class="section-label">Режим «через звонок»</div>
        ${f('peer', 'VPS exit (host:port, DTLS)', { ph: '203.0.113.9:56000' })}
        ${f('secret', 'Общий секрет (DTLS)', { type: 'password' })}
        ${f('identity', 'DTLS identity (опц., keyring)')}
        ${f('turn_server', 'Свой TURN (host:port). Пусто — брать креды из звонка VK', { ph: '203.0.113.9:3478' })}
        ${f('turn_user', 'TURN username')}
        ${f('turn_pass', 'TURN password', { type: 'password' })}
        ${f('lab_url', 'turnlab URL (войти в комнату как участник)', { ph: 'http://127.0.0.1:8080' })}
        ${f('lab_room', 'Комната turnlab', { ph: 'lab' })}
        ${f('lab_name', 'Имя в комнате turnlab', { ph: 'turnvpn' })}
        ${f('vk_link', 'vk.ru/call/join/<token>')}
        ${f('token', 'Токен звонка (из браузера, после капчи)')}
        ${f('app_key', 'OK application key')}
        <div style="height:14px"></div>
      </div>
      <button class="btn" id="save">Сохранить</button>
    </div>`;
}

function wireSettings() {
  document.getElementById('back').onclick = () => { collect(); view = 'home'; render(); };
  document.getElementById('save').onclick = async () => {
    collect();
    try { await App().SaveConfig(cfg); toast('Сохранено'); view = 'home'; render(); }
    catch (e) { toast('Ошибка: ' + errText(e)); }
  };
  document.getElementById('gen').onclick = async () => {
    try {
      const kp = await App().GenerateKeypair();
      cfg.wg_key = kp.priv; cfg.wg_pub = kp.pub;
      document.getElementById('f_wg_pub').value = kp.pub;
      toast('Ключ создан');
    } catch (e) { toast('Ошибка: ' + errText(e)); }
  };
  document.getElementById('copy').onclick = () => {
    const v = document.getElementById('f_wg_pub').value;
    if (v) { navigator.clipboard?.writeText(v); toast('Скопировано'); }
  };
}

// collect reads every settings field back into cfg.
function collect() {
  const keys = ['endpoint', 'wg_pub', 'wg_server_pub', 'wg_addr', 'mtu',
    'peer', 'secret', 'identity', 'turn_server', 'turn_user', 'turn_pass',
    'lab_url', 'lab_room', 'lab_name', 'vk_link', 'token', 'app_key'];
  for (const k of keys) {
    const el = document.getElementById('f_' + k);
    if (!el) continue;
    cfg[k] = k === 'mtu' ? (parseInt(el.value, 10) || 1420) : el.value.trim();
  }
  const sr = document.getElementById('f_split_ru');
  if (sr) cfg.split_ru = sr.checked;
}

/* ---------------- helpers ---------------- */

function modeLabel(m) { return (MODES.find(x => x.id === m) || MODES[0]).label; }
function esc(s) { return String(s).replace(/[&<>"']/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c])); }
function errText(e) { return (e && e.message) ? e.message : String(e); }

let toastTimer;
function toast(msg) {
  let t = document.querySelector('.toast');
  if (!t) { t = document.createElement('div'); t.className = 'toast'; document.body.appendChild(t); }
  t.textContent = msg; t.classList.add('show');
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => t.classList.remove('show'), 1800);
}

window.addEventListener('DOMContentLoaded', boot);
