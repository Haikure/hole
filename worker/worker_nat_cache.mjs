import { WORKER_VERSION, versionAtLeast } from './software_version.mjs';
import { decodeBase64, validBase64 } from './worker_validation.mjs';

const prefix = 'nat-cache:';
const minimum = '1.1.2';
const limit = 128;
const utf8 = new TextEncoder();
export const MAX_NAT_CACHE_TTL_SECONDS = 6 * 60 * 60;

export function cacheTTL(env) {
  const seconds = String(env.NAT_CACHE_TTL_SECONDS ?? '1800');
  return /^\d+$/.test(seconds) ? Math.min(MAX_NAT_CACHE_TTL_SECONDS, Number(seconds)) : 0;
}

export function cacheCapable(version) {
  return versionAtLeast(WORKER_VERSION, minimum) && versionAtLeast(version, minimum);
}

// Only the socket attachment receives this key. It never authorizes membership.
export async function cacheOwner(member, claim, nonce) {
  if (!cacheCapable(member.core_version) || !validBase64(claim?.key, 32, 32) ||
      !validBase64(claim.signature, 64, 64)) return;
  try {
    const key = await crypto.subtle.importKey('raw', decodeBase64(claim.key, 32), 'Ed25519', false, ['verify']);
    const room = btoa(String.fromCharCode(...utf8.encode(member.declaration.room)));
    const text = ['hole-nat-cache-v1', nonce, room, member.device_name, member.runtime_id,
      member.cert_fingerprint, member.declaration.id].join('\n');
    if (await crypto.subtle.verify('Ed25519', key, decodeBase64(claim.signature, 64), utf8.encode(text))) return claim.key;
  } catch { /* Cache failure must not block a normal authenticated join. */ }
}

// SQLite Room storage. Only the bounded expiry index is needed at wake-up.
// A half-confirmed commit is intentionally volatile, scoped to one ICE generation.
export class NATCache {
  constructor(storage, env) {
    this.kv = storage?.kv;
    this.ttl = this.kv ? cacheTTL(env) : 0;
    this.index = new Map(this.kv?.get('nat-cache-index') ?? []);
    this.pending = new WeakMap();
    this.prune();
  }

  prune() {
    const now = Date.now();
    let changed = false;
    for (const [key, entry] of this.index) {
      const until = Math.min(entry.until, entry.sampled + this.ttl * 1000);
      if (!this.ttl || until <= now) {
        this.index.delete(key);
        this.kv.delete(prefix + key);
        changed = true;
      } else if (entry.until !== until) {
        entry.until = until;
        changed = true;
      }
    }
    if (changed) this.kv.put('nat-cache-index', [...this.index]);
  }

  deadline(next) {
    for (const entry of this.index.values()) next = Math.min(next ?? Infinity, entry.until);
    return next;
  }

  enabled(record) {
    return this.ttl && record.direct_stage === 'punch' && record.phase === 'direct' && !record.round &&
      !record.room_control && !record.relay_required && !record.peer_relay && !record.blocked &&
      record.local_management && record.punch_start === 'worker-rtt-v1' &&
      record.punch_calibration === 'barrier-v1' && record.punch_schedule === 'ordered-v1' && record.core_versions?.length === 2 &&
      record.core_versions.every(cacheCapable);
  }

  notice(record, ws) {
    if (!this.enabled(record) || !ws || ws.proxy) return;
    const key = ws?.deserializeAttachment()?.nat_owner;
    const entry = this.index.get(key);
    if (!key || !entry || entry.until <= Date.now()) return {ttl:this.ttl};
    return {ttl:this.ttl, revision:entry.revision, expires_at:entry.until, sealed:this.kv.get(prefix + key)};
  }

  confirm(record, member, ws, message, punchModel) {
    const win = message.punch_success;
    const name = member.device_name;
    const i = name === record.a ? 0 : 1;
    if (!this.enabled(record) || !record.ice || message.path_type !== 'direct' || member.auth_mode !== 'pake-cpace-v1' ||
        member.runtime_id !== record.runtime[i] || member.transport_epoch !== record.epochs[i] ||
        !Number.isInteger(win?.round) || !Number.isInteger(win.trial) || ws.proxy) return false;
    const lists = [record.a,record.b].map(n => record.ice[n]?.punch ?? []);
    const matches = p => p.round === win.round && p.trial === win.trial;
    if (!lists[0].some(p => p.kind === 'go' && matches(p)) ||
        !lists.every(list => list.some(p => p.kind === 'calibrated' && p.result === 'ok' && matches(p)) &&
          !list.some(p => p.kind === 'abort' || p.kind === 'failed' && p.round === win.round))) return false;
    const wins = this.pending.get(record.ice) ?? [];
    const key = ws.deserializeAttachment()?.nat_owner;
    const model = punchModel(lists[i],win.round);
    if (!model || model.status !== 'complete') return false;
    const sampled = Date.parse(model.probed_at);
    const until = Math.min(sampled + this.ttl * 1000, model.cache_until ?? Infinity);
    wins[i] = {round:win.round, trial:win.trial, key, sampled, until,
      revision:win.revision, sealed:validBase64(win.sealed,8192,29) ? win.sealed : undefined};
    this.pending.set(record.ice, wins);
    if (!wins[1-i] || wins[1-i].round !== win.round || wins[1-i].trial !== win.trial ||
        ![record.a,record.b].every(n => record.established[n]?.generation === record.generation &&
          record.established[n].path_type === 'direct')) return false;
    this.pending.delete(record.ice);
    this.prune();
    let changed = false;
    for (const w of wins) {
      if (!w.key || !w.sealed || !Number.isFinite(w.sampled) || w.sampled > Date.now() ||
          !Number.isSafeInteger(w.until) || w.until <= Date.now()) continue;
      const old = this.index.get(w.key);
      // An expired slot may accept a fresh sample carrying its former revision.
      if (old && (old.revision !== w.revision || old.sampled > w.sampled) ||
          (!old && this.index.size >= limit)) continue;
      this.kv.put(prefix + w.key, w.sealed);
      this.index.set(w.key, {revision:crypto.randomUUID(), sampled:w.sampled, until:w.until});
      changed = true;
    }
    if (changed) this.kv.put('nat-cache-index', [...this.index]);
    return changed;
  }
}
