import { RoomICE, TurnBroker, iceJoinFields, negotiateProfile, recordPhase, ICE_PROFILE, FIXED_PROFILE, RELAY_ONLY_POLICY, VOICE_MEMBER_LIMIT, HOLE_VERSION } from "./worker_ice.mjs";
import { RoomControl, MAX_DECLARATION } from "./worker_room.mjs";
import { validBase64, validDeviceName, validMappingID, validRoomName, validSessionID, validText, validUint64 } from './worker_validation.mjs';
import { WORKER_VERSION, modernMember } from "./software_version.mjs";
import { cacheCapable, cacheOwner } from './worker_nat_cache.mjs';
import { PAIR_CACHE_VERSION } from './worker_pair_cache.mjs';
import { handlePanel, PanelSessions, PANEL_SESSION_NAME } from "./worker_panel.mjs";
export { TurnBroker };
const ROOM_PATH = "/ws";
const MAX_MESSAGE_SIZE = 256 * 1024;
const JOIN_TIMEOUT_MS = 10_000;
const PENDING_JOIN_LIMIT = 16;
const SIGNAL_SOCKET_LIMIT = 32;
// Bump when persisted member validation or normalization changes.
const MEMBER_SCHEMA_VERSION = 1;
const encoder = new TextEncoder();

export default {
  async fetch(request, env) {
    const url = new URL(request.url);

    const panelResponse = await handlePanel(request, env, passwordMatches);
    if (panelResponse) return panelResponse;

    if (url.pathname !== ROOM_PATH) {
      return new Response("Not found", { status: 404 });
    }

    // 密码门禁放在最前面：校验失败时绝不去解析 room、更不去触碰 DO，
    // 否则每个扫到 /ws 的请求都会实例化一个 Durable Object 白白消耗额度。
    if (!(await authorized(request, env))) {
      return new Response("unauthorized", { status: 401 });
    }

    if (request.headers.get("Upgrade")?.toLowerCase() !== "websocket") {
      return new Response("WebSocket upgrade required", { status: 426 });
    }

    const room = url.searchParams.get("room");
    if (!validRoomName(room)) {
      return new Response("room is required", { status: 400 });
    }
    if (room === PANEL_SESSION_NAME) return new Response('reserved room name', { status: 400 });

    const id = env.ROOMS.idFromName(room);
    return env.ROOMS.get(id).fetch(request);
  },
};

// 用 wrangler secret put PASSWORD 设置。未配置时拒绝一切（fail closed）：
// 部署完忘了配密码就等于门禁不存在，宁可全员 401 也不能裸奔。
async function authorized(request, env) {
  const expected = env.PASSWORD;
  if (typeof expected !== "string" || expected.length === 0) {
    console.error("PASSWORD secret 未配置，拒绝所有信令连接");
    return false;
  }
  const header = request.headers.get("Authorization") ?? "";
  const [scheme, ...rest] = header.split(" ");
  if (scheme?.toLowerCase() !== "bearer" || rest.length === 0) return false;
  return passwordMatches(rest.join(" "), expected);
}

async function passwordMatches(password, expected) {
  if (typeof password !== 'string' || typeof expected !== 'string' || !expected) return false;
  const presented = new TextEncoder().encode(password);
  const wanted = new TextEncoder().encode(expected);
  if (presented.length !== wanted.length) return false;
  try {
    // workerd 提供的常数时间比较，避免逐字节比较泄露时序信息。
    return crypto.subtle.timingSafeEqual(presented, wanted);
  } catch {
    return false;
  }
}

function panelTransportRoute(record, established, phases) {
  if (established.includes('peer_relay') || phases.includes('peer_relay')) return record.peer_relay?.device ? { kind: 'peer_relay', device: record.peer_relay.device } : null;
  if (!record.hole?.error && (established.includes('hole') || phases.includes('hole'))) return record.hole?.device ? { kind: 'hole', device: record.hole.device } : null;
  if (established.includes('relay') || phases.some(phase => typeof phase === 'string' && phase.startsWith('relay_'))) return { kind: 'turn' };
  return null;
}

function panelTransportPath(record) {
  const established = [record.a, record.b].map(name => record.established?.[name]?.generation === record.generation ? record.established[name].path_type : '');
  const phases = [0, 1].map(index => record.peer_relay ? 'peer_relay' : record.profile === FIXED_PROFILE ? 'fixed' : record.round_mode ? recordPhase(record, record.round ?? 0, index) : record.phase);
  const punch = [record.a, record.b].map(name => {
    const last = record.ice?.[name]?.punch?.at(-1);
    return last ? { kind: last.kind, round: last.round, result: last.result } : null;
  });
  return { generation: record.generation, phases, direct_stage: record.direct_stage, round: record.round,
    established, punch, hole_error: record.hole?.error ?? '', route: panelTransportRoute(record, established, phases) };
}

// 成员声明、设备连接图和传输记录保存在 storage。
// WebSocket attachment 只保存设备名，断开 WS 不代表设备连接已失效。
// Hibernation 唤醒时构造函数会重新执行，内存里的 members/roomToken
// 都会丢失，每个事件入口先 loadState() 从持久层重建。
// attachment 仅保留设备名、验证过的缓存公钥和限速等连接状态。
// 完整成员数据留在 Storage API。
export class Room {
  constructor(state, env = {}) {
    this.state = state;
    this.env = env;
    this.ice = new RoomICE(this, state, env);
    this.members = new Map();
    this.registered = new Map();
    this.control = new RoomControl(this, state);
    this.joining = new Map();
    this.roomToken = null;
    this.loaded = false;
    this.panelLast = '';
    this.panelDirty = true;
  }

  async fetch(request) {
    if (new URL(request.url).pathname === '/__panel_session' && request.method === 'POST') {
      this.panelSessions ||= new PanelSessions(this.state, this.env);
      return this.panelSessions.fetch(request);
    }
    if (new URL(request.url).pathname === '/__panel_room' && request.method === 'POST') {
      const data = await request.json();
      if (typeof data.revoke === 'string') {
        for (const ws of this.state.getWebSockets()) if (panelAttachment(ws) && ws.deserializeAttachment().session === data.revoke) ws.close(1008, 'panel session ended');
        return new Response(null, { status: 204 });
      }
      // A lookup must not initialize an unknown room. Older rooms may have
      // only the token persisted before auth_mode was introduced.
      const exists = this.authMode || await this.state.storage.get('auth_mode') || await this.state.storage.get('token');
      return new Response(null, { status: exists ? 204 : 404 });
    }
    if (request.headers.get("Upgrade")?.toLowerCase() !== "websocket") {
      return new Response("WebSocket upgrade required", { status: 426 });
    }

    await this.loadState();
    await this.ice.setRoomName(new URL(request.url).searchParams.get("room"));
    const isPanel = new URL(request.url).pathname !== ROOM_PATH;
    if (isPanel && this.state.getWebSockets().filter(ws => panelAttachment(ws)).length >= 32) return new Response('too many viewers', { status: 429 });
    const expires = Number(request.headers.get('X-Hole-Panel-Expires'));
    const session = request.headers.get('X-Hole-Panel-Session');
    if (isPanel && (!this.authMode || !/^[a-f0-9]{64}$/.test(session ?? '') || !Number.isFinite(expires) || expires <= Date.now())) return new Response(null, { status: 403 });
    if (!isPanel) {
      this.expirePendingJoins();
      const sockets = this.state.getWebSockets().filter(ws => socketOpen(ws) && !panelAttachment(ws));
      if (sockets.length >= SIGNAL_SOCKET_LIMIT || sockets.filter(ws => memberName(ws) === null).length >= PENDING_JOIN_LIMIT) return new Response('too many signaling connections', { status: 429 });
    }
    const pair = new WebSocketPair();
    const client = pair[0];
    const server = pair[1];
    // acceptWebSocket 而非 ws.accept()：socket 关联到 DO 并允许休眠，
    // 空闲时实例被逐出内存但连接不断。
    this.state.acceptWebSocket(server);
    if (isPanel) server.serializeAttachment({ panel: 'authorized', session, expires });
    else {
      server.serializeAttachment({ join_deadline: Date.now() + JOIN_TIMEOUT_MS });
      await this.ice.scheduleCleanup();
    }
    return new Response(null, { status: 101, webSocket: client });
  }

  joinOpen(ws) {
    if (!socketOpen(ws)) return false;
    const deadline = ws.deserializeAttachment()?.join_deadline;
    if (Number.isFinite(deadline) && deadline <= Date.now()) {
      ws.close(1008, 'join timeout');
      return false;
    }
    return true;
  }

  expirePendingJoins() {
    for (const ws of this.state.getWebSockets()) if (!panelAttachment(ws) && memberName(ws) === null) this.joinOpen(ws);
  }

  pendingJoinDeadline() {
    let next = null;
    for (const ws of this.state.getWebSockets()) {
      if (!socketOpen(ws) || panelAttachment(ws) || memberName(ws) !== null) continue;
      const deadline = ws.deserializeAttachment()?.join_deadline;
      if (Number.isFinite(deadline)) next = Math.min(next ?? Infinity, deadline);
    }
    return next;
  }

  // loadState 从 storage 重建休眠期间丢失的内存状态。
  // Share one reconstruction across events, including asynchronous key imports.
  async loadState() {
    if (this.loaded) return;
    if (!this.loading) this.loading = this.restoreState().finally(() => { this.loading = null; });
    return this.loading;
  }

  async restoreState() {
    this.roomToken = (await this.state.storage.get("token")) ?? null;
    this.authMode = (await this.state.storage.get('auth_mode')) ?? (this.roomToken === null ? null : 'shared-secret');
    this.members.clear();
    this.registered.clear();
    // Signed declarations bind the room name, which must be loaded first.
    await this.ice.init();
    const migrate = await this.state.storage.get('member_schema_version') !== MEMBER_SCHEMA_VERSION;
    for (const [key, stored] of await this.state.storage.list({ prefix: 'member:' })) {
      let member;
      try {
        member = restoreMember(stored);
        if (!member || key !== memberKey(member.device_name) || member.auth_mode !== this.authMode ||
            member.auth_mode !== 'pake-cpace-v1' && member.token !== this.roomToken) throw new Error('invalid stored member');
        if (migrate && modernMember(member)) {
          await this.control.certificate(member);
          await this.control.verifyDeclaration(member);
        }
      } catch {
        // A bad historical record must not prevent healthy members waking up.
        await this.state.storage.delete(key);
        continue;
      }
      if (migrate) await this.state.storage.put(key, member);
      this.registered.set(member.device_name, { member, ws: null });
    }
    if (migrate) await this.state.storage.put('member_schema_version', MEMBER_SCHEMA_VERSION);
    for (const ws of this.state.getWebSockets()) {
      const name = memberName(ws);
      if (name === null && socketOpen(ws) && !panelAttachment(ws)) {
        const attachment = ws.deserializeAttachment() ?? {};
        // Give sockets accepted before this limit was deployed one deadline.
        if (!Number.isFinite(attachment.join_deadline)) ws.serializeAttachment({ ...attachment, join_deadline: Date.now() + JOIN_TIMEOUT_MS });
        this.joinOpen(ws);
      }
      if (name === null || this.members.has(name)) continue;
      const member = this.registered.get(name)?.member;
      if (member) {
        const entry = { ws, member };
        this.members.set(name, entry);
        this.registered.set(name, entry);
      } else {
        detach(ws);
        ws.close(4002, 'unsupported client protocol');
      }
    }
    await this.control.init();
    this.control.rebuild();
    // Reconcile persisted topology against the sockets that actually survived
    // hibernation, including closes whose attachment is already gone.
    const resumeNames = new Set();
    for (const record of this.ice.records.values()) {
      if (!this.members.has(record.a)) resumeNames.add(record.a);
      if (!this.members.has(record.b)) resumeNames.add(record.b);
    }
    await this.reconcile(resumeNames);
    this.loaded = true;
  }

  async alarm() {
    if (await this.state.storage.get('panel_session_key')) {
      this.panelSessions ||= new PanelSessions(this.state, this.env);
      await this.panelSessions.alarm();
      return;
    }
    await this.loadState();
    this.expirePendingJoins();
    await this.ice.expireOffline();
    await this.pruneMembers();
    this.broadcastPanel();
  }

  async webSocketMessage(ws, raw) {
    if (!this.joinOpen(ws)) return;
    if (!panelAttachment(ws) && memberName(ws) === null && !this.ice.takeRate(ws, 8)) {
      sendError(ws, 'rate_limited', 'too many messages before join');
      ws.close(1008, 'join rate limited');
      return;
    }
    if (typeof raw !== "string") return;
    const messageBytes = raw.length > MAX_MESSAGE_SIZE ? raw.length : encoder.encode(raw).length;
    if (messageBytes > MAX_MESSAGE_SIZE) {
      sendError(ws, "message_too_large", "message is too large");
      return;
    }

    let message;
    try {
      message = JSON.parse(raw);
    } catch {
      sendError(ws, "invalid_json", "message must be valid JSON");
      return;
    }

    if (!message || typeof message !== "object" || typeof message.type !== "string") { sendError(ws, "invalid_json", "message must be an object with a type"); return; }
    const memberMessage = ['join','member_update'].includes(message.type) && message.auth_mode === 'pake-cpace-v1';
    const limit = message.type === 'room_graph' ? MAX_MESSAGE_SIZE : memberMessage ? 128 * 1024 : 64 * 1024;
    if (messageBytes > limit) { sendError(ws, "message_too_large", `message exceeds ${limit / 1024} KiB`); return; }
    await this.loadState();
    if (!this.joinOpen(ws)) return;
    const panel = panelAttachment(ws);
    if (panel) {
      const attachment = ws.deserializeAttachment();
      const authorized = panel === 'authorized' && attachment.expires > Date.now();
      if (message.type === 'watch' && authorized) {
        ws.serializeAttachment({ ...attachment, panel: 'watching' });
        send(ws, this.panelSnapshot());
      } else {
        sendError(ws, 'panel_auth_failed', '面板会话无效或已过期');
        ws.close(1008, 'panel authorization failed');
      }
      return;
    }
    try {
      if (message.type === "join") {
        await this.handleJoin(ws, message);
        return;
      }

      const name = memberName(ws);
      const entry = name !== null ? this.members.get(name) : undefined;
      if (!entry || entry.ws !== ws) {
        sendError(ws, "not_joined", "join before sending other messages");
        return;
      }

      if (message.type === "member_update") {
        await this.handleMemberUpdate(ws, message);
        return;
      }

      if (message.type === 'peer_auth') {
        if (entry.member.auth_mode !== 'pake-cpace-v1' || !this.ice.takeRate(ws, 64, 'auth')) return;
        const auth = message.peer_auth, target = this.members.get(message.to_peer_id);
        if (!auth || !target || target.member.auth_mode !== 'pake-cpace-v1' || message.to_peer_id === name ||
            !['request','hello','reply','confirm','ack'].includes(auth.stage) || !validSessionID(auth.session) ||
            (auth.data !== undefined && !validBase64(auth.data, 1024)) ||
            auth.from?.device !== name || auth.from?.runtime !== entry.member.runtime_id || auth.from?.fingerprint !== entry.member.cert_fingerprint ||
            auth.to?.device !== target.member.device_name || auth.to?.runtime !== target.member.runtime_id || auth.to?.fingerprint !== target.member.cert_fingerprint) return;
        const identity = member => ({device:member.device_name, runtime:member.runtime_id, fingerprint:member.cert_fingerprint});
        send(target.ws, {type:'peer_auth', peer_auth:{from:identity(entry.member), to:identity(target.member),
          session:auth.session, stage:auth.stage, ...(auth.data === undefined ? {} : {data:auth.data})}});
        return;
      }

      if (message.type === 'room_graph') {
        if (!modernMember(entry.member) || !this.ice.takeRate(ws)) { sendError(ws, 'room_graph_rejected', '房间图上报未通过版本或频率检查'); return; }
        if (await this.control.update(message.room_frames)) {
          this.control.rebuild();
          await this.broadcastRoomState();
          await this.reconcile();
          await this.ice.scheduleCleanup();
        }
        return;
      }

      if (message.type === 'pair_cache_end') {
        if (entry.member.pair_cache_version===PAIR_CACHE_VERSION && this.ice.takeRate(ws)) this.ice.pairs.endFromMember(ws,message.pair_end);
        await this.ice.scheduleCleanup();
        return;
      }

      if (message.type === 'room_pause') {
        // Ignore legacy pause requests and keep their authenticated socket alive.
        return;
      }

      if (await this.ice.handle(ws, entry.member, message, messageBytes)) return;

      if (message.type === "leave") {
        await this.state.storage.delete(memberKey(name));
        this.registered.delete(name);
        this.control.nodes.delete(name);
        this.control.rebuild();
        await this.broadcastRoomState();
        await this.reconcile();
        ws.close(1000, "left room");
        return;
      }

      sendError(ws, "unknown_message", "unknown message type");
    } catch (error) {
      sendError(ws, "server_error", error instanceof Error ? error.message : "server error");
    } finally {
      await this.control.flush();
      this.broadcastPanel();
    }
  }

  async handleJoin(ws, message) {
    if (memberName(ws) !== null || this.joining.has(ws)) {
      sendError(ws, "already_joined", "this socket already joined");
      return;
    }

    this.joining.set(ws, message.device_name);
    try {
      await this.joinMember(ws, message);
    } finally {
      this.joining.delete(ws);
      await this.ice.scheduleCleanup();
    }
  }

  async joinMember(ws, message) {
    const member = validateJoin(message);
    if (!member) {
      sendError(ws, "invalid_join", "invalid join message");
      return;
    }

    if (this.authMode && this.authMode !== member.auth_mode) {
      sendError(ws,'auth_mode_mismatch','房间认证方式已变化，请使用新的房间名并更新所有客户端'); return;
    }
    if (member.auth_mode !== 'pake-cpace-v1' && this.roomToken !== null && member.token !== this.roomToken) {
      sendError(ws, "invalid_token", "token does not match this room");
      ws.close(1008, "invalid token");
      return;
    }

    let owner;
    if (member.auth_mode === 'pake-cpace-v1') {
      const attachment = ws.deserializeAttachment() ?? {};
      if (!attachment.join_challenge || !message.join_proof) {
        const nonce = attachment.join_challenge ?? [...crypto.getRandomValues(new Uint8Array(32))].map(n => n.toString(16).padStart(2,'0')).join('');
        ws.serializeAttachment({ ...attachment, join_deadline: attachment.join_deadline ?? Date.now() + JOIN_TIMEOUT_MS, join_challenge: nonce });
        const offer = this.ice.cache.ttl && cacheCapable(member.core_version);
        const pairOffer = this.ice.pairs.kv && member.pair_cache_version===PAIR_CACHE_VERSION;
        send(ws, {type:'join_challenge', join_challenge:nonce,
          ...(offer || pairOffer ? {worker_version:WORKER_VERSION} : {}),
          ...(offer ? {nat_cache:{ttl:this.ice.cache.ttl}} : {}), ...(pairOffer ? {pair_cache_version:PAIR_CACHE_VERSION} : {})});
        return;
      }
      try { await this.control.verifyJoin(member, message.join_proof, attachment.join_challenge); }
      catch { sendError(ws, 'invalid_join_proof', '入房挑战签名无效'); return; }
      if (this.ice.cache.ttl || this.ice.pairs.kv && member.pair_cache_version===PAIR_CACHE_VERSION) owner = await cacheOwner(member, message.nat_cache_claim, attachment.join_challenge);
    }

    if (modernMember(member)) {
      try { await this.control.certificate(member); await this.control.verifyDeclaration(member); await this.control.ensureKey(); }
      catch { sendError(ws, 'invalid_certificate', '设备证书无效或声明校验失败'); return; }
    }
    // Certificate operations can outlive the deadline or a socket close.
    if (!this.joinOpen(ws)) return;

    if (this.ice.staleJoin(member)) { sendError(ws, "stale_client_epoch", "旧网络代次已失效"); ws.close(4001, "stale client epoch"); return; }
    if ((!this.members.has(member.device_name) && this.members.size >= 16) || (!this.registered.has(member.device_name) && this.registered.size >= 128)) { sendError(ws, "member_limit", "房间成员记录达到上限"); return; }

    // Certificate and key initialization can let another join claim the room.
    // Check and claim its token before yielding or replacing any membership.
    if (this.authMode && this.authMode !== member.auth_mode) { sendError(ws,'auth_mode_mismatch','房间认证方式不一致'); return; }
    if (member.auth_mode !== 'pake-cpace-v1' && this.roomToken !== null && member.token !== this.roomToken) {
      sendError(ws, "invalid_token", "token does not match this room");
      ws.close(1008, "invalid token");
      return;
    }
    const claimMode = !this.authMode;
    if (claimMode) this.authMode = member.auth_mode;
    const claimToken = member.auth_mode !== 'pake-cpace-v1' && this.roomToken === null;
    if (claimToken) this.roomToken = member.token;
    if (claimMode) {
      await this.state.storage.put('auth_mode', this.authMode);
    }
    if (claimToken) {
      await this.state.storage.put("token", member.token);
    }

    // Allow a reconnect to replace a stale WebSocket session.
    const existing = this.registered.get(member.device_name);
    if (member.auth_mode === 'pake-cpace-v1' && existing && existing.member.cert_fingerprint !== member.cert_fingerprint &&
        this.control.component(member.device_name).some(device => this.control.direct(device))) {
      sendError(ws, 'device_name_in_use', '同名设备仍在线，请使用不同的设备名');
      ws.close(1008, 'device name in use');
      return;
    }
    if (existing) {
      try {
        existing.ws?.close(4001, "replaced by reconnect");
      } catch {
        // The old socket may already be closed.
      }
      // 服务端 close 后 socket 可能仍以 CLOSING 状态留在 getWebSockets 里，
      // 清空 attachment 让后续重建把它排除掉。
      detach(existing.ws);
      this.members.delete(member.device_name);
      // A same-runtime signal reconnect can replace its WebSocket before the
      // close callback runs. Keep an unchanged authenticated ICE generation;
      // the new socket will replay it through transport_sync. A changed
      // declaration still takes the normal fresh-generation path.
      const sameMappings = JSON.stringify(existing.member.provide.map(item => item.id).sort()) === JSON.stringify(member.provide.map(item => item.id).sort()) &&
        JSON.stringify(existing.member.consume.map(item => item.id).sort()) === JSON.stringify(member.consume.map(item => item.id).sort());
      const sameDeclaration = sameResumeDeclaration(existing.member, member);
      const resumable = sameMappings && sameDeclaration && (modernMember(member) || this.ice.hasOnlineTransport(member.device_name, member));
      if (!modernMember(member) && !resumable && sameMappings) await this.ice.markOfflineForReconnect(member.device_name);
      if (existing.member.runtime_id !== member.runtime_id || existing.member.cert_fingerprint !== member.cert_fingerprint) this.control.nodes.delete(member.device_name);
    }

    await this.state.storage.put(memberKey(member.device_name), member);
    ws.serializeAttachment({ device_name: member.device_name, ...(owner ? {nat_owner:owner} : {}),
      ...(member.pair_cache_version===PAIR_CACHE_VERSION ? {pair_runtime:member.runtime_id} : {}) });
    this.members.set(member.device_name, { ws, member });
    this.registered.set(member.device_name, { ws, member });
    this.control.rebuild();

    send(ws, {
      type: "joined",
      signal_version: 2,
      auth_mode: member.auth_mode,
      lease_renewal: !modernMember(member),
      live_config: true,
      signal_resume: true,
      worker_version: WORKER_VERSION,
      state_revision: String(this.control.revision),
      ...(modernMember(member) ? { room_public_key: this.control.publicKey } : {}),
      hole_version: HOLE_VERSION,
      relay_only_policy: RELAY_ONLY_POLICY,
      room_members: [...this.members.keys()],
    });
    await this.broadcastRoomState();
    await this.reconcile();
    this.ice.resumePending();
  }

  async handleMemberUpdate(ws, message) {
    const reject = (code, text) => send(ws, {type:"error", code, message:text, request_id:message.request_id});
    if (!this.ice.takeRate(ws)) { reject("rate_limited", "配置更新过于频繁"); return; }
    const name = memberName(ws);
    const member = validateJoin(message);
    if (!member || member.signal_version !== 2 || !validSessionID(message.request_id) || !validUint64(message.member_revision, true)) {
      reject("invalid_member_update", "在线配置声明无效"); return;
    }
    try {
      if (modernMember(member)) await this.control.certificate(member);
      await this.control.verifyDeclaration(member);
    } catch { reject('invalid_certificate','设备证书无效或声明校验失败'); return; }
    // Verification yields to reconnects, closes and later revisions.
    const entry = this.registered.get(name);
    if (!entry || entry.ws !== ws || memberName(ws) !== name || !socketOpen(ws)) return;
    const previous = entry.member;
    if (["device_name", "auth_mode", "token", "runtime_id", "cert_fingerprint"].some(key => member[key] !== previous[key]) ||
        BigInt(member.transport_epoch) < BigInt(previous.transport_epoch)) {
      reject("member_identity_changed", "在线更新不能替换身份或回退网络代次"); return;
    }
    const revision = BigInt(message.member_revision), current = BigInt(previous.member_revision ?? "0");
    if (revision <= current) {
      if (revision === current && message.request_id === previous.update_request_id) {
        send(ws, {type:"member_updated", request_id:message.request_id, member_revision:message.member_revision});
      } else reject("stale_member_revision", "配置修订已失效");
      return;
    }
    member.member_revision = message.member_revision;
    member.update_request_id = message.request_id;
    entry.member = member;
    try { await this.state.storage.put(memberKey(name), member); }
    catch (error) {
      if (entry.member === member) entry.member = previous;
      throw error;
    }
    if (this.registered.get(name) !== entry || entry.ws !== ws || entry.member !== member) return;
    this.control.rebuild();
    // ACK precedes all topology notifications for this accepted declaration.
    send(ws, {type:"member_updated", request_id:message.request_id, member_revision:message.member_revision});
    await this.broadcastRoomState();
    await this.reconcile();
  }

  async webSocketClose(ws, code, reason, wasClean) {
    await this.loadState();
    await this.removeMember(ws, !wasClean && code !== 1000);
    await this.ice.scheduleCleanup();
    await this.control.flush();
    this.broadcastPanel();
  }

  async webSocketError(ws, error) {
    await this.loadState();
    await this.removeMember(ws, true);
    await this.ice.scheduleCleanup();
    await this.control.flush();
    this.broadcastPanel();
  }

  panelSnapshot() {
    const graph = this.control.snapshot(false);
    const members = graph.members.map(m => ({ device_name: m.device_name, ...(m.platform ? { platform: m.platform } : {}), voice: m.voice, core_version: m.core_version,
      signal_online: m.signal_online, signal_recovering: m.signal_recovering, group_id: m.group_id, services: m.services }));
    const transports = [...this.ice.records.values()].filter(r => r.online).map(r => {
      // The candidate owns r's generation during an upgrade. Keep drawing the
      // retained route until both endpoints acknowledge the replacement.
      const active = r.upgrade ? { ...r, ...r.upgrade.active, ice: {} } : r;
      const upgrade = r.upgrade ? { ...panelTransportPath(r), target: r.upgrade.target,
        starting: r.upgrade.bootstrap === true,
        idle: r.upgrade.idle === true, committed: r.upgrade.committed === true,
        prepared: [r.a, r.b].map(name => r.upgrade.prepared?.[name] === true) } : null;
      if (upgrade?.starting && !upgrade.target) upgrade.target = 'direct';
      return { id: r.id, a: r.a, b: r.b, ...panelTransportPath(active), profile: r.profile, blocked: r.blocked ?? '',
        relay_required: r.relay_required, voice: r.voice === true, upgrade,
        mappings: (r.mappings ?? []).map(m => m.mapping_id), control: r.room_control === true,
      };
    }).sort((a, b) => a.a.localeCompare(b.a) || a.b.localeCompare(b.b));
    return { type: 'panel_snapshot', worker_version: WORKER_VERSION, members, groups: graph.groups, links: graph.links.map(l => ({from:l.from,to:l.to})), transports };
  }

  broadcastPanel() {
    const watchers = this.state.getWebSockets().filter(ws => {
      if (!panelAttachment(ws)) return false;
      const attachment = ws.deserializeAttachment();
      if (!Number.isFinite(attachment.expires) || attachment.expires <= Date.now()) { ws.close(1008, 'panel session expired'); return false; }
      return attachment.panel === 'watching';
    });
    if (!watchers.length) { this.panelLast = ''; return; }
    if (!this.panelDirty && this.panelLast) return;
    const snapshot = this.panelSnapshot(), serialized = JSON.stringify(snapshot);
    this.panelDirty = false;
    if (serialized === this.panelLast) return;
    this.panelLast = serialized;
    for (const ws of watchers) { try { ws.send(serialized); } catch {} }
  }

  // attachment may already be gone when the close callback arrives. Keep
  // delegated members and identities needed by retained transports; prune
  // unreachable, unreferenced declarations after reconciling the graph.
  async removeMember(ws, resumable = false) {
    const name = memberName(ws) ?? findBySocket(this.registered, ws);
    const ended = this.ice.pairs.signalClosed(ws.deserializeAttachment(),this.control,this.registered,ws,this.ice.records.values());
    for (const record of ended ?? []) await this.ice.persist(record);
    detach(ws);
    if (name === null) return;
    const entry = this.registered.get(name);
    if (!entry || entry.ws !== ws) return;

    if (modernMember(entry.member)) entry.ws = null;
    else {
      this.registered.delete(name);
      await this.state.storage.delete(memberKey(name));
    }
    this.control.rebuild();
    await this.broadcastRoomState();
    // Online state may disappear; room authentication and transport generations remain.
    const canResume = resumable && this.ice.hasOnlineTransport(name, entry.member);
    await this.reconcile(canResume ? new Set([name]) : new Set());
  }

  async pruneMembers() {
    const retained = new Set([...this.members.keys(), ...this.joining.values()]);
    for (const record of this.ice.records.values()) {
      // Offline records still need their declarations for same-runtime resume,
      // including a selected third-party relay that may reconnect separately.
      for (const name of [record.a, record.b, record.hole?.device, record.peer_relay?.device]) retained.add(name);
    }
    const keys = [];
    let graphChanged = false;
    for (const [name, entry] of this.registered) {
      if (entry.ws || retained.has(name)) continue;
      this.registered.delete(name);
      graphChanged = this.control.nodes.delete(name) || graphChanged;
      keys.push(memberKey(name));
    }
    if (keys.length) await this.state.storage.delete(keys);
    if (graphChanged) {
      this.panelDirty = true;
      await this.state.storage.put('room_nodes', [...this.control.nodes.values()].map(value => value.frame));
    }
  }

  // room_members remains the legacy string list in joined messages. Voice
  // clients consume this versioned object snapshot instead.
  async broadcastRoomState() {
    const members = [...this.members.values()]
      .map(({ member }) => ({ device_name: member.device_name, ...(member.platform ? { platform: member.platform } : {}), voice: member.voice === true }))
      .sort((a, b) => a.device_name.localeCompare(b.device_name));
    for (const { ws, member } of this.members.values()) if (!modernMember(member)) send(ws, { type: "room_state", version: 1, members });
    await this.control.publishSnapshot();
  }

  async reconcile(resumeNames = new Set()) {
    const icePairs = new Set();
    const entries = [...this.members.values()];
    const voiceEntries = entries.filter(entry => entry.member.voice === true && !entry.member.voice_forward_only)
      .sort((a, b) => Number(b.member.voice_server === b.member.device_name) - Number(a.member.voice_server === a.member.device_name) || a.member.device_name.localeCompare(b.member.device_name));
    const allowedVoice = new Set(voiceEntries.slice(0, VOICE_MEMBER_LIMIT).map(entry => entry.member.device_name));
    for (const entry of entries) if (entry.member.voice && entry.member.voice_forward_only) allowedVoice.add(entry.member.device_name);
    for (const entry of voiceEntries.slice(VOICE_MEMBER_LIMIT)) {
      send(entry.ws, { type: "error", code: "voice_capacity", message: `语音房参与者上限为 ${VOICE_MEMBER_LIMIT}` });
    }

    // consume 只按 id 配对：id 在房间内被多台设备同时提供时无法确定对端，
    // 跳过这些映射并向相关成员发 error，避免静默无输出的配置错误。
    const providersById = new Map();
    for (const entry of entries) {
      for (const provide of entry.member.provide) {
        const list = providersById.get(provide.id) ?? [];
        list.push(entry);
        providersById.set(provide.id, list);
      }
    }
    for (const [id, list] of providersById) {
      if (list.length < 2) continue;
      const message = `映射 ${id} 被多台设备同时提供（${list.map((entry) => entry.member.device_name).join("、")}），已跳过配对`;
      for (const entry of list) {
        send(entry.ws, { type: "error", code: "duplicate_provide_id", mapping_id: id, message });
      }
      for (const entry of entries) {
        if (!list.includes(entry) && entry.member.consume.some((c) => c.id === id)) {
          send(entry.ws, { type: "error", code: "duplicate_provide_id", mapping_id: id, message });
        }
      }
    }

    for (let i = 0; i < entries.length; i += 1) {
      for (let j = i + 1; j < entries.length; j += 1) {
        const left = entries[i], right = entries[j];
        const pairMappings = [...matchingPairs(left, right, providersById), ...matchingPairs(right, left, providersById)];
        const voicePair = left.member.voice === true && right.member.voice === true &&
          (left.member.voice_group ?? '') === (right.member.voice_group ?? '') &&
          (left.member.voice_server ?? '') === (right.member.voice_server ?? '') &&
          (!left.member.voice_server || [left.member.device_name, right.member.device_name].includes(left.member.voice_server)) &&
          allowedVoice.has(left.member.device_name) && allowedVoice.has(right.member.device_name);
        if (!pairMappings.length && !voicePair) continue;
        if ((left.member.fixed_endpoint || right.member.fixed_endpoint) && (left.member.relay_only || right.member.relay_only)) {
          for (const entry of [left, right]) send(entry.ws, {type:"error",code:"fixed_relay_conflict",message:"固定入口直连与对端仅中继要求冲突"});
          continue;
        }
        const profile = negotiateProfile(left.member, right.member);
        if (profile !== ICE_PROFILE && profile !== FIXED_PROFILE) {
          for (const entry of [left, right]) send(entry.ws, {type:"error",code:"protocol_mismatch",message:"设备软件版本或连接方式不兼容，请同步更新客户端"});
          continue;
        }
        await this.ice.activate(left, right, pairMappings, icePairs, voicePair);
      }
    }
    await this.ice.finish(icePairs, resumeNames);
    await this.pruneMembers();
  }
}

function findBySocket(members, ws) {
  for (const [name, entry] of members) {
    if (entry.ws === ws) return name;
  }
  return null;
}

function socketOpen(ws) {
  return !ws.closed && (ws.readyState === undefined || ws.readyState === 1);
}

// attachment 在连接关闭后可能为 null，deserializeAttachment 本身不会抛错。
function memberName(ws) {
  let attachment;
  try {
    attachment = ws.deserializeAttachment();
  } catch {
    return null;
  }
  if (attachment && typeof attachment.device_name === "string") {
    return attachment.device_name;
  }
  return null;
}

function panelAttachment(ws) {
  try { return ws.deserializeAttachment()?.panel ?? null; } catch { return null; }
}

function detach(ws) {
  try {
    ws.serializeAttachment(null);
  } catch {
    // The socket may already be closed.
  }
}

function sameResumeDeclaration(left, right) {
  const normalize = value => {
    const copy = { ...value };
    delete copy.candidates;
    delete copy.member_revision;
    delete copy.update_request_id;
    copy.provide = [...(copy.provide ?? [])].sort((a, b) => a.id.localeCompare(b.id));
    copy.consume = [...(copy.consume ?? [])].sort((a, b) => a.id.localeCompare(b.id));
    return copy;
  };
  return JSON.stringify(normalize(left)) === JSON.stringify(normalize(right));
}

function memberKey(name) {
  return `member:${name}`;
}

function restoreMember(stored) {
  if (!stored || typeof stored !== 'object' || Array.isArray(stored)) return null;
  const message = { ...stored };
  // Stored members include defaults that are omitted from join messages.
  for (const key of ['fixed_endpoint', 'relay_policy', 'relay_pairing', 'peer_relay_version', 'hole_device']) {
    if (message[key] === '') delete message[key];
  }
  if (message.hole_serve === null) delete message.hole_serve;
  const member = validateJoin(message);
  if (!member) return null;
  if (stored.member_revision !== undefined) {
    if (!validUint64(stored.member_revision, true) || !validSessionID(stored.update_request_id)) return null;
    member.member_revision = stored.member_revision;
    member.update_request_id = stored.update_request_id;
  } else if (stored.update_request_id !== undefined) return null;
  return member;
}

// 按单一方向匹配：left 的 provide 与 right 的 consume，id 对上即配对。
// id 被多台设备同时提供时跳过（reconcile 已向相关成员发 error）；
// service 是否有效由共享核心在收到 transport_ready 后自行校验。
function matchingPairs(left, right, providersById) {
  const matches = [];
  for (const consume of right.member.consume) {
    const providers = providersById.get(consume.id);
    if (!providers || providers.length !== 1 || providers[0] !== left) continue;
    const provide = left.member.provide.find((entry) => entry.id === consume.id);
    if (!provide) continue;
    matches.push({
      id: provide.id,
      provider: left.member.device_name,
      service: provide.service,
      provider_device: left.member.device_name,
      consumer_device: right.member.device_name,
      consumer_expose: consume.expose,
    });
  }
  return matches;
}

function validateJoin(message) {
  const pake = message.auth_mode === 'pake-cpace-v1';
  if (pake ? message.token !== undefined || !message.declaration || encoder.encode(JSON.stringify(message.declaration)).length > MAX_DECLARATION || !message.discovery_declaration || encoder.encode(JSON.stringify(message.discovery_declaration)).length > 5*1024 : typeof message.token !== "string" && typeof message.token !== "number") return null;
  if (!validDeviceName(message.device_name)) return null;
  if (message.platform !== undefined && !['cli', 'desktop', 'Minecraft', 'phone', 'wear'].includes(message.platform)) return null;
  if (!Array.isArray(message.provide) || !Array.isArray(message.consume) || message.provide.length + message.consume.length > 64) return null;
  const iceFields = iceJoinFields(message);
  if (!iceFields) return null;

  const provide = message.provide.map(normalizeProvide);
  if (provide.some((entry) => entry === null)) return null;
  if (new Set(provide.map((entry) => entry.id)).size !== provide.length) return null;

  const consume = message.consume.map(normalizeConsume);
  if (consume.some((entry) => entry === null)) return null;
  if (new Set(consume.map((entry) => entry.id)).size !== consume.length) return null;

  const certFingerprint = normalizeFingerprint(message.cert_fingerprint);
  if (certFingerprint === null) return null;

  return {
    ...iceFields,
    voice_group: message.voice_group ?? '',
    voice_server: message.voice_server ?? '',
    voice_forward_only: message.voice_forward_only === true,
    voice: message.voice === true,
    ...(pake ? {declaration:message.declaration,discovery_declaration:message.discovery_declaration} : {token:String(message.token)}),
    device_name: message.device_name,
    ...(message.platform ? { platform: message.platform } : {}),
    device_id: message.device_name,
    provide,
    consume,
    cert_fingerprint: certFingerprint,
  };
}

// provide 的 service 是 provider 设备上的监听地址，协议必须显式声明。
function normalizeProvide(entry) {
  if (!entry || typeof entry !== "object") return null;
  if (!validMappingID(entry.id)) return null;
  const service = entry.service;
  if (!service || typeof service !== "object") return null;
  const protocol = service.protocol;
  if (protocol !== "tcp" && protocol !== "udp") return null;
  if (!validText(service.addr, 255) || !service.addr || !validPort(service.port)) return null;
  const discovery = entry.discovery ?? '';
  if (discovery !== '' && (discovery !== 'minecraft' || protocol !== 'tcp' || /\u0085/.test(entry.id))) return null;
  let minecraft;
  if (entry.minecraft !== undefined) {
    const m = entry.minecraft;
    const clean = (value, limit) => typeof value === 'string' && new TextEncoder().encode(value).length <= limit && !/[\u0000-\u001f\u007f-\u009f]/.test(value);
    if (discovery !== 'minecraft' || !m || typeof m !== 'object' || !clean(m.description, 192) || !clean(m.version, 32) || !m.version ||
        !Number.isInteger(m.online) || m.online < 0 || m.online > 1000000 || !Number.isInteger(m.max) || m.max < 0 || m.max > 1000000) return null;
    minecraft = {description: m.description, version: m.version, online: m.online, max: m.max};
  }
  return {
    id: entry.id,
    service: { protocol, addr: service.addr, port: Number(service.port) },
    ...(discovery ? {discovery} : {}),
    ...(minecraft ? {minecraft} : {}),
  };
}

// consume 只声明 id 与 expose：id 对应某台设备 provide 的映射（房间内唯一），
// 提供者由配对得出，expose 是本机监听地址。
function normalizeConsume(entry) {
  if (!entry || typeof entry !== "object") return null;
  if (!validMappingID(entry.id)) return null;
  const expose = normalizeHostPort(entry.expose);
  if (!expose) return null;
  return { id: entry.id, expose };
}

function normalizeHostPort(endpoint) {
  if (!endpoint || typeof endpoint !== "object") return null;
  if (!validText(endpoint.addr, 255) || !endpoint.addr || !validPort(endpoint.port)) return null;
  return { addr: endpoint.addr, port: Number(endpoint.port) };
}

function validPort(port) {
  return Number.isInteger(Number(port)) && Number(port) >= 1 && Number(port) <= 65535;
}

// 证书指纹是数据面认证的根：两端只接受证书指纹与信令下发一致的 QUIC 对端。
// 必须是 64 位小写 hex；缺字段按空串处理，客户端会拒绝没有 peer_fingerprint
// 的 mapping_ready，保证旧记录不会退化成无认证的数据面。
function normalizeFingerprint(value) {
  if (value === undefined || value === null || value === "") return "";
  if (typeof value !== "string" || !/^[a-f0-9]{64}$/.test(value)) return null;
  return value;
}

function send(socket, message) {
  try {
    socket.send(JSON.stringify(message));
  } catch {
    // The close event removes disconnected members.
  }
}

function sendError(socket, code, message) {
  send(socket, { type: "error", code, message });
}
