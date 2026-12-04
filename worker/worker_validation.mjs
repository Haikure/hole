const encoder = new TextEncoder();

export function validText(value, maximum) {
  return typeof value === 'string' && value.length <= maximum && !/[\uD800-\uDFFF]/u.test(value) && encoder.encode(value).length <= maximum;
}

export const validRoomName = value => validText(value, 128) && value !== '';
export const validDeviceName = value => typeof value === 'string' && value.length > 0 && value.length <= 128 && !/[^A-Za-z0-9._-]/.test(value);
export const validMappingID = value => validText(value, 64) && value !== '' && !/[\s\u0000-\u001f\u007f-\u009f]/u.test(value);
export const validSessionID = value => typeof value === 'string' && value.length === 32 && /^[a-f0-9]{32}$/.test(value) && value !== '0'.repeat(32);

export function validUint64(value, positive = false) {
  return typeof value === 'string' && value.length > 0 && value.length <= 20 && !/[^0-9]/.test(value) &&
    (value === '0' ? !positive : value[0] !== '0') && BigInt(value) <= 0xffffffffffffffffn;
}

// Limits refer to decoded bytes; padding can give different payload sizes the
// same encoded length. Only the canonical encoding emitted by Go is accepted.
function base64Text(value, maximum) {
  if (typeof value !== 'string' || value.length > 4 * Math.ceil(maximum / 3) || value.length % 4 !== 0) throw new Error('invalid base64');
  const text = atob(value);
  if (text.length > maximum || btoa(text) !== value) throw new Error('invalid base64');
  return text;
}

export function validBase64(value, maximum, minimum = 0) {
  try { return base64Text(value, maximum).length >= minimum; } catch { return false; }
}

export function decodeBase64(value, maximum) {
  return Uint8Array.from(base64Text(value, maximum), c => c.charCodeAt(0));
}
