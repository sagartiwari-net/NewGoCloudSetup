const BASE32 = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567';
const PADDING_BY_REMAINDER = [0, -1, 6, -1, 4, 3, -1, 1];

export const PERIOD_MS = 30_000;

// Accepts a plain Base32 key, a key with spaces/dashes, or a full otpauth:// link.
export function cleanKeyInput(input) {
  let raw = String(input || '').trim();
  if (/^otpauth:\/\//i.test(raw)) {
    try {
      raw = new URL(raw).searchParams.get('secret') || '';
    } catch {
      return '';
    }
  }
  return raw.replace(/[\s-]+/g, '');
}

export function decodeKey(input) {
  input = cleanKeyInput(input);
  const normalized = input.toUpperCase().replace(/\s+/g, '');
  const secret = normalized.replace(/=+$/, '');
  const padding = normalized.length - secret.length;
  const expectedPadding = PADDING_BY_REMAINDER[secret.length % 8];

  if (!/^[A-Z2-7]+$/.test(secret) || expectedPadding < 0 || (padding && padding !== expectedPadding)) {
    return null;
  }

  const bytes = new Uint8Array(Math.floor(secret.length * 5 / 8));
  let buffer = 0;
  let bits = 0;
  let offset = 0;

  for (const character of secret) {
    buffer = (buffer << 5) | BASE32.indexOf(character);
    bits += 5;
    if (bits >= 8) {
      bits -= 8;
      bytes[offset++] = buffer >> bits;
      buffer &= (1 << bits) - 1;
    }
  }

  return buffer === 0 ? { secret, bytes } : null;
}

export function importKey(bytes) {
  return crypto.subtle.importKey('raw', bytes, { name: 'HMAC', hash: 'SHA-1' }, false, ['sign']);
}

export async function generateCode(key, counter, digits = 6) {
  const message = new ArrayBuffer(8);
  new DataView(message).setBigUint64(0, BigInt(counter));
  const signature = new DataView(await crypto.subtle.sign('HMAC', key, message));
  const offset = signature.getUint8(signature.byteLength - 1) & 15;
  const value = signature.getUint32(offset) & 0x7fffffff;
  return String(value % (10 ** digits)).padStart(digits, '0');
}
