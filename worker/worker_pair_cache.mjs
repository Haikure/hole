import { validBase64 } from './worker_validation.mjs';

export const PAIR_CACHE_VERSION = 'pair-cache-v1';
export const PAIR_CACHE_TTL_MS = 180_000;
const limit = 128, ownerLimit = 32;
const indexKey = 'pair-cache-index';
const metaKey = key => 'pair-cache-meta:' + key;
const sealedKey = (key, owner) => 'pair-cache-sealed:' + JSON.stringify([key, owner]);
const pairKey = owners => JSON.stringify([...owners].sort());
const ownerOf = ws => !ws?.proxy && ws?.deserializeAttachment?.()?.nat_owner;
export const validPairEnd = value => typeof value?.revision === 'string' && value.revision.length > 0 &&
  value.revision.length <= 256 && Number.isSafeInteger(value.end_at) && value.end_at > 0;

// Metadata changes independently of the two immutable, owner-encrypted payloads.
// All indices are bounded and reconstructed from SQLite once after hibernation.
export class PairCache {
  constructor(storage) {
    this.kv = storage?.kv;
    this.transaction = fn => storage?.transactionSync ? storage.transactionSync(fn) : fn();
    this.entries = new Map(); this.owners = new Map(); this.revisions = new Map(); this.participants = new Map();
    for (const key of this.kv?.get(indexKey) ?? []) {
      const entry = this.kv.get(metaKey(key));
      if (entry?.owners?.length === 2 && entry.names?.length === 2 && entry.runtime?.length === 2) this.link(key, entry);
    }
    this.prune();
  }
  link(key, entry) {
    this.entries.set(key, entry); this.revisions.set(entry.revision, key);
    for (const owner of entry.owners) {
      const keys = this.owners.get(owner) ?? new Set(); keys.add(key); this.owners.set(owner, keys);
    }
    for (let i = 0; i < 2; i++) {
      const participant = JSON.stringify([entry.names[i], entry.runtime[i]]);
      const keys = this.participants.get(participant) ?? new Set(); keys.add(key); this.participants.set(participant, keys);
    }
  }
  unlink(key) {
    const entry = this.entries.get(key); if (!entry) return;
    this.entries.delete(key); this.revisions.delete(entry.revision);
    for (const owner of entry.owners) {
      const keys = this.owners.get(owner); keys?.delete(key); if (!keys?.size) this.owners.delete(owner);
    }
    for (let i = 0; i < 2; i++) {
      const participant = JSON.stringify([entry.names[i], entry.runtime[i]]), keys = this.participants.get(participant);
      keys?.delete(key); if (!keys?.size) this.participants.delete(participant);
    }
  }
  removeAll(keys) {
    if (!keys.length) return;
    const removed = new Set(keys);
    this.transaction(() => {
      for (const key of keys) {
        const entry = this.entries.get(key); if (!entry) continue;
        this.kv.delete(metaKey(key));
        for (const owner of entry.owners) this.kv.delete(sealedKey(key, owner));
      }
      this.kv.put(indexKey, [...this.entries.keys()].filter(key => !removed.has(key)));
    });
    for (const key of keys) this.unlink(key);
  }
  remove(key) { this.removeAll([key]); }
  prune() {
    const now = Date.now();
    this.removeAll([...this.entries].filter(([, entry]) => entry.rejected ||
      entry.end_at && entry.end_at + PAIR_CACHE_TTL_MS <= now).map(([key]) => key));
  }
  deadline(next) {
    for (const entry of this.entries.values()) if (entry.rejected || entry.end_at)
      next = Math.min(next ?? Infinity, entry.rejected ? Date.now() : entry.end_at + PAIR_CACHE_TTL_MS);
    return next;
  }
  owner(record, member, ws) {
    if (!ws?.proxy) return ownerOf(ws);
    const side = record.a === member.device_name ? 0 : 1;
    if (record.cache_runtime?.[side] === member.runtime_id) return record.cache_owners?.[side];
    const owners = new Set();
    for (const key of this.participants.get(JSON.stringify([member.device_name, member.runtime_id])) ?? []) {
      const entry = this.entries.get(key), i = entry.names.indexOf(member.device_name);
      owners.add(entry.owners[i]);
    }
    return owners.size === 1 ? [...owners][0] : undefined;
  }
  configure(record, a, b) {
    const before = JSON.stringify([record.pair_cache_version ?? '', record.cache_owners ?? [], record.cache_runtime ?? []]);
    const owners = [a, b].map(endpoint => this.owner(record, endpoint.member, endpoint.ws));
    const enabled = this.kv && [a, b].every(endpoint => endpoint.member.pair_cache_version === PAIR_CACHE_VERSION &&
      endpoint.member.auth_mode === 'pake-cpace-v1') &&
      owners.every(Boolean) && owners[0] !== owners[1] && record.profile === 'ice-quic-mux-v1' && !record.relay_required;
    record.pair_cache_version = enabled ? PAIR_CACHE_VERSION : '';
    record.cache_owners = enabled ? owners : [];
    record.cache_runtime = enabled ? [a.member.runtime_id, b.member.runtime_id] : [];
    return before !== JSON.stringify([record.pair_cache_version, record.cache_owners, record.cache_runtime]);
  }
  enabled(record) {
    return this.kv && record.pair_cache_version === PAIR_CACHE_VERSION && record.cache_owners?.length === 2 &&
      record.local_management && !record.room_control && !record.relay_required && !record.peer_relay && !record.blocked;
  }
  start(record) {
    record.pair_resume = null;
    if (!this.enabled(record)) return false;
    this.prune();
    const key = pairKey(record.cache_owners), entry = this.entries.get(key);
    // A lookup cannot invent a disconnection time for an old connected entry.
    if (!entry?.end_at || entry.rejected || entry.end_at + PAIR_CACHE_TTL_MS <= Date.now()) return false;
    record.pair_resume = { key, revision: entry.revision };
    record.direct_stage = 'pair'; record.phase = 'direct'; record.round = 0;
    return true;
  }
  notice(record, ws, name) {
    if (!this.enabled(record)) return;
    const side = record.a === name ? 0 : record.b === name ? 1 : -1;
    if (side < 0) return;
    const member = {device_name:name, runtime_id:record.runtime[side]}, owner = this.owner(record, member, ws);
    if (owner !== record.cache_owners[side]) return;
    const notice = { version: PAIR_CACHE_VERSION, owner, peer_owner: record.cache_owners[1 - side], server_now: Date.now() };
    const key = pairKey(record.cache_owners), entry = this.entries.get(key);
    if (!entry || entry.rejected || !entry.end_at ||
        entry.end_at + PAIR_CACHE_TTL_MS <= notice.server_now) return notice;
    if (record.direct_stage === 'pair' && entry.revision !== record.pair_resume?.revision) return notice;
    const sealed = this.kv.get(sealedKey(key, owner));
    return sealed ? { ...notice, revision:entry.revision, end_at:entry.end_at, sealed } : notice;
  }
  makeRoom(owners) {
    this.prune();
    const evict = keys => {
      const candidate = [...keys].map(key => [key, this.entries.get(key)]).filter(([, entry]) => entry?.end_at)
        .sort((a, b) => a[1].end_at - b[1].end_at)[0];
      if (!candidate) return false;
      this.remove(candidate[0]); return true;
    };
    for (const owner of owners) while ((this.owners.get(owner)?.size ?? 0) >= ownerLimit)
      if (!evict(this.owners.get(owner))) return false;
    while (this.entries.size >= limit) if (!evict(this.entries.keys())) return false;
    return true;
  }
  confirm(record, member, ws, message) {
    const success = message.pair_success, owner = this.owner(record, member, ws), side = record.a === member.device_name ? 0 : 1;
    if (!this.enabled(record) || !['punch', 'pair'].includes(record.direct_stage) || message.path_type !== 'direct' ||
        record.phase !== 'direct' || member.auth_mode !== 'pake-cpace-v1' || !record.ice ||
        member.runtime_id !== record.runtime[side] || member.transport_epoch !== record.epochs[side] ||
        owner !== record.cache_owners[side] || success?.peer_owner !== record.cache_owners[1 - side] ||
        !validBase64(success.sealed, 8192, 29)) return false;
    const revision = record.id + '/' + record.generation;
    if (record.pair_committed === revision) return false;
    if (record.direct_stage === 'punch') {
      const lists = [record.a,record.b].map(name => record.ice[name]?.punch ?? []);
      const matches = value => value.round === success.round && value.trial === success.trial;
      if (!Number.isInteger(success.round) || !Number.isInteger(success.trial) ||
          !lists[0].some(value => value.kind === 'go' && matches(value)) ||
          !lists.every(list => list.some(value => value.kind === 'calibrated' && value.result === 'ok' && matches(value)) &&
            !list.some(value => value.kind === 'abort' || value.kind === 'failed' && value.round === success.round))) return false;
    }
    // RoomICE persists this generation after every success report. Keep each
    // ciphertext there until both endpoints confirm, including across hibernation.
    record.ice[member.device_name] = { ...record.ice[member.device_name], pair_success: {
      revision, owner, peer_owner:success.peer_owner, sealed:success.sealed,
      round:success.round ?? 0, trial:success.trial ?? 0,
    } };
    const wins = [record.a,record.b].map((name, i) => {
      const win = record.ice[name]?.pair_success;
      return win?.revision === revision && win.owner === record.cache_owners[i] &&
        win.peer_owner === record.cache_owners[1 - i] ? win : undefined;
    });
    if (!wins.every(Boolean) || wins[0].round !== wins[1].round || wins[0].trial !== wins[1].trial ||
        ![record.a, record.b].every(name => record.established?.[name]?.generation === record.generation &&
        record.established[name].path_type === 'direct')) return false;
    for (const name of [record.a,record.b]) delete record.ice[name].pair_success;
    const key = pairKey(record.cache_owners), old = this.entries.get(key);
    if (old?.revision === revision) { record.pair_committed = revision; return false; }
    const endAt = record.pair_signal_end?.revision === revision ? record.pair_signal_end.end_at : 0;
    if (endAt && endAt + PAIR_CACHE_TTL_MS <= Date.now()) {
      record.pair_committed = revision; this.prune(); return false;
    }
    if (!old && !this.makeRoom(record.cache_owners)) return false;
    const entry = { owners: [...record.cache_owners], names: [record.a, record.b], runtime: [...record.runtime],
      revision, created_at: Date.now(), end_at:endAt };
    this.transaction(() => {
      for (let i = 0; i < 2; i++) this.kv.put(sealedKey(key, entry.owners[i]), wins[i].sealed);
      this.kv.put(metaKey(key), entry);
      if (!old) this.kv.put(indexKey, [...this.entries.keys(), key]);
    });
    if (old) this.unlink(key);
    this.link(key, entry); record.pair_committed = revision;
    return true;
  }
  end(key, revision, at) {
    const entry = this.entries.get(key);
    if (!entry || entry.revision !== revision || !Number.isSafeInteger(at) || at <= 0) return;
    at = Math.min(at, Date.now());
    if (!entry.end_at || at < entry.end_at) { entry.end_at = at; this.kv.put(metaKey(key), entry); }
  }
  endFromMember(ws, value) {
    if (!validPairEnd(value)) return;
    const key = this.revisions.get(value.revision), entry = this.entries.get(key);
    if (entry?.owners.includes(ownerOf(ws))) this.end(key, value.revision, value.end_at);
  }
  endFromNode(node) {
    for (const value of node.pair_ends ?? []) {
      const key = this.revisions.get(value.revision), entry = this.entries.get(key), side = entry?.names.indexOf(node.device_name);
      if (side >= 0 && entry.runtime[side] === node.runtime_id) this.end(key, value.revision, value.end_at);
    }
  }
  signalClosed(attachment, control, registered, closedSocket, records = []) {
    const name = attachment?.device_name, current = registered.get(name);
    const runtime = attachment?.pair_runtime ?? current?.member.runtime_id;
    if (!name || !runtime || current?.ws && current.ws !== closedSocket ||
        current?.member.runtime_id && current.member.runtime_id !== runtime) return;
    const group = control.component(name);
    if (group.some(device => { const ws=control.direct(device); return ws && ws!==closedSocket; })) return;
    const members = new Map(group.map(device => [device, registered.get(device)?.member.runtime_id ?? (device === name ? runtime : '')]));
    const now = Date.now();
    for (const [key, entry] of this.entries) if (entry.names.some((device, i) => members.get(device) === entry.runtime[i]))
      this.end(key, entry.revision, now);
    const changed = [];
    // A success report can be queued until signaling returns. Retain the loss
    // time for its generation even before both ciphertexts have been committed.
    for (const record of records) if (this.enabled(record) && record.phase === 'direct' &&
        [record.a, record.b].some((device, i) => members.get(device) === record.runtime[i])) {
      const revision = record.id + '/' + record.generation;
      if (record.pair_signal_end?.revision !== revision || record.pair_signal_end.end_at > now) {
        record.pair_signal_end = {revision, end_at:now}; changed.push(record);
      }
    }
    return changed;
  }
  reject(record) {
    const resume = record.pair_resume, entry = resume && this.entries.get(resume.key);
    if (entry?.revision === resume.revision) { entry.rejected = true; this.kv.put(metaKey(resume.key), entry); }
    record.pair_resume = null;
    this.prune();
  }
}
