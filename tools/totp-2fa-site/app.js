import { decodeKey, generateCode, importKey, PERIOD_MS } from './totp.js';
import createQr from './vendor/qrcode.js';

const get = (id) => document.getElementById(id);
const form = get('key-form');
const input = get('secret');
const visibility = get('visibility');
const error = get('key-error');
const clear = get('clear');
const result = get('result');
const spokenCode = get('spoken-code');
const digitCells = get('code').querySelectorAll('.digits span');
const demoBadge = get('demo-badge');
const nextCode = get('next-code');
const countdown = get('countdown');
const progress = get('progress');
const copy = get('copy-code');
const copyLabel = get('copy-label');
const copyStatus = get('copy-status');
const showQr = get('show-qr');
const qrDialog = get('qr');
const canvas = get('qr-canvas');
const qrError = get('qr-error');
const openShare = get('open-share');
const shareDialog = get('share');
const copyShare = get('copy-share');
const shareManual = get('share-manual');
const shareUrl = get('share-url');
const shareStatus = get('share-status');
const help = get('help');
const demoSecret = 'GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ';

let generation = 0;
let active = null;
let copyTimeout;

function showError(message = '') {
  input.setAttribute('aria-invalid', String(Boolean(message)));
  error.textContent = message;
  error.hidden = !message;
}

function setVisibility(shown) {
  input.type = shown ? 'text' : 'password';
  visibility.toggleAttribute('data-shown', shown);
  visibility.title = shown ? 'Hide key' : 'Show key';
  visibility.setAttribute('aria-label', visibility.title);
}

function showDigits(value = '') {
  const display = value || '––––––';
  digitCells.forEach((cell, index) => { cell.textContent = display[index]; });
  spokenCode.textContent = value ? value.split('').join(' ') : 'No code generated';
}

function reset() {
  generation += 1;
  active = null;
  clearTimeout(copyTimeout);
  result.removeAttribute('data-active');
  demoBadge.hidden = true;
  copy.disabled = true;
  copyLabel.textContent = 'Copy code';
  copyStatus.textContent = '';
  showQr.disabled = true;
  openShare.disabled = true;
  showDigits();
  nextCode.textContent = '—';
  countdown.textContent = '—';
  progress.style.transform = 'scaleX(0)';
  result.style.removeProperty('--left');
  delete result.dataset.urgency;
  if (qrDialog.open) qrDialog.close();
  if (shareDialog.open) shareDialog.close();
  clearShare();
  showError();
  clear.disabled = input.value.length === 0;
}

async function start(shared = false) {
  reset();
  const request = generation;
  const data = input.value.length <= input.maxLength ? decodeKey(input.value) : null;
  if (!data) {
    if (shared) {
      input.value = '';
      clear.disabled = true;
      showError('This customer link is invalid. Ask the sender for a new link.');
    } else {
      showError(input.value.trim() ? 'Enter a valid Base32 key using A–Z and 2–7.' : 'Enter your authenticator key to generate a code.');
    }
    input.focus();
    return;
  }

  if (!globalThis.crypto?.subtle) {
    showError('Open this page over HTTPS to generate a code.');
    return;
  }

  try {
    const key = await importKey(data.bytes);
    if (request !== generation) return;
    active = { key, secret: data.secret, current: null, upcoming: null, counter: null, requested: null };
    demoBadge.hidden = data.secret !== demoSecret;
    tick();
  } catch {
    if (request === generation) showError('Could not read the key. Please try again.');
  }
}

function tick() {
  const session = active;
  if (!session) return;
  const now = Date.now();
  const counter = Math.floor(now / PERIOD_MS);
  const remaining = PERIOD_MS - (now % PERIOD_MS);
  const label = Math.ceil(remaining / 1000) + ' s left';
  if (countdown.textContent !== label) countdown.textContent = label;
  progress.style.transform = 'scaleX(' + remaining / PERIOD_MS + ')';
  result.style.setProperty('--left', (remaining / PERIOD_MS).toFixed(4));
  result.dataset.urgency = remaining < 5000 ? 'crit' : remaining < 10000 ? 'warn' : 'ok';

  if (session.requested === counter) return;
  session.requested = counter;
  refreshCodes(session, counter);
}

async function refreshCodes(session, counter) {
  try {
    const current = session.counter === counter - 1
      ? session.upcoming
      : generateCode(session.key, counter);
    const [code, next] = await Promise.all([current, generateCode(session.key, counter + 1)]);
    if (active !== session || session.requested !== counter) return;

    session.counter = counter;
    session.current = code;
    session.upcoming = next;
    showDigits(code);
    nextCode.textContent = next.slice(0, 3) + ' ' + next.slice(3);
    result.setAttribute('data-active', '');
    copy.disabled = false;
    showQr.disabled = false;
    openShare.disabled = false;
  } catch {
    if (active !== session || session.requested !== counter) return;
    reset();
    showError('Could not generate a code. Please try again.');
  }
}

async function copyText(value, focusTarget) {
  try {
    await navigator.clipboard.writeText(value);
    return true;
  } catch {
    const selection = document.createElement('textarea');
    selection.className = 'sr-only';
    selection.value = value;
    selection.readOnly = true;
    const container = focusTarget.closest('dialog[open]') ?? document.body;
    container.append(selection);
    selection.select();
    try {
      return document.execCommand('copy');
    } catch {
      return false;
    } finally {
      selection.remove();
      if (!focusTarget.disabled) focusTarget.focus();
    }
  }
}

async function copyCode() {
  const session = active;
  if (!session?.current) return;

  const counter = Math.floor(Date.now() / PERIOD_MS);
  const code = session.counter === counter ? session.current : session.counter === counter - 1 ? session.upcoming : null;
  if (!code) {
    tick();
    return;
  }

  const copied = await copyText(code, copy);
  if (active !== session) return;
  copyLabel.textContent = copied ? 'Copied' : 'Copy failed';
  copyStatus.textContent = copied ? 'Code copied to clipboard.' : 'Could not copy the code.';
  clearTimeout(copyTimeout);
  copyTimeout = setTimeout(() => {
    copyLabel.textContent = 'Copy code';
    copyStatus.textContent = '';
  }, 1800);
}

function clearShare() {
  shareUrl.value = '';
  shareManual.hidden = true;
  shareStatus.textContent = '';
}

async function copyCustomerLink() {
  const session = active;
  if (!session || !shareDialog.open) return;
  const url = new URL('./', window.location.href);
  url.hash = new URLSearchParams({ key: session.secret }).toString();
  const copied = await copyText(url.href, copyShare);

  if (active !== session || !shareDialog.open) return;
  if (copied) {
    clearShare();
    shareStatus.textContent = 'Customer link copied.';
  } else {
    shareUrl.value = url.href;
    shareManual.hidden = false;
    shareUrl.select();
  }
}

function openSharedKey() {
  const params = new URLSearchParams(window.location.hash.slice(1));
  if (!params.has('key')) return;

  const url = new URL(window.location.href);
  url.hash = '';
  window.history.replaceState(window.history.state, '', url);
  input.value = params.get('key');
  setVisibility(false);
  start(true);
}

function drawQr(secret) {
  const label = encodeURIComponent('2FA Code Generator');
  const uri = 'otpauth://totp/' + label + '?secret=' + secret + '&issuer=' + label + '&digits=6&period=30';
  const qr = createQr(0, 'M');
  qr.addData(uri, 'Byte');
  qr.make();

  const modules = qr.getModuleCount();
  const border = 4;
  const moduleSize = 8;
  const width = (modules + 2 * border) * moduleSize;
  canvas.width = canvas.height = width;
  const context = canvas.getContext('2d');
  context.fillStyle = '#fff';
  context.fillRect(0, 0, width, width);
  context.fillStyle = '#080d18';
  for (let row = 0; row < modules; row += 1) {
    for (let column = 0; column < modules; column += 1) {
      if (qr.isDark(row, column)) {
        context.fillRect((column + border) * moduleSize, (row + border) * moduleSize, moduleSize, moduleSize);
      }
    }
  }
}

form.addEventListener('submit', (event) => {
  event.preventDefault();
  start();
});
input.addEventListener('input', reset);
visibility.addEventListener('click', () => setVisibility(input.type === 'password'));
get('demo').addEventListener('click', () => {
  input.value = demoSecret;
  setVisibility(false);
  start();
});
clear.addEventListener('click', () => {
  input.value = '';
  setVisibility(false);
  input.focus();
  reset();
});

copy.addEventListener('click', copyCode);
showQr.addEventListener('click', () => {
  if (!active) return;
  try {
    drawQr(active.secret);
    canvas.hidden = false;
    qrError.hidden = true;
  } catch {
    canvas.hidden = true;
    qrError.hidden = false;
    qrError.textContent = 'Could not generate the QR code.';
  }
  qrDialog.showModal();
});
qrDialog.addEventListener('close', () => {
  canvas.width = canvas.height = 0;
  canvas.hidden = true;
});

openShare.addEventListener('click', () => {
  if (active) shareDialog.showModal();
});
copyShare.addEventListener('click', copyCustomerLink);
shareDialog.addEventListener('close', clearShare);

get('open-help').addEventListener('click', () => help.showModal());
for (const dialog of [help, qrDialog, shareDialog]) {
  dialog.addEventListener('click', (event) => {
    if (event.target === dialog) dialog.close();
  });
}
document.addEventListener('visibilitychange', () => {
  if (!document.hidden) tick();
});
window.addEventListener('hashchange', openSharedKey);
window.addEventListener('pagehide', () => {
  input.value = '';
  setVisibility(false);
  reset();
});

openSharedKey();
setInterval(tick, 125);
