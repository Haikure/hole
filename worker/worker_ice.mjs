import { WORKER_VERSION, modernMember, versionAtLeast } from './software_version.mjs';
import { MAX_NAT_CACHE_TTL_SECONDS, NATCache } from './worker_nat_cache.mjs';
import { PAIR_CACHE_VERSION, PairCache } from './worker_pair_cache.mjs';
import { validBase64, validDeviceName, validRoomName, validSessionID, validUint64 as decimal } from './worker_validation.mjs';
import { clearUpgrade, grantUpgradeActive, handleUpgrade, finishUpgrade, finishParallelDirect, scanPeerUpgrades, startParallel, retryStartupHole, activeRecord, snapshot, relayParent } from './worker_upgrade.mjs';
const encoder = new TextEncoder();

function proofKey(message) {
  if (message.type === 'pair_cache') return JSON.stringify([message.type, message.pair]);
  if (message.type==='nat_status') return 'nat_status';
  return JSON.stringify([message.type,message.ufrag??'',message.pwd??'',message.candidate??'',message.end_of_candidates===true,message.punch??null,message.nat??null]);
}
function withProof(cached, message) {
  const proof=cached.proofs?.[proofKey(message)];
  return proof ? {...message,peer_proof:proof} : message;
}

// ICE signaling is scoped by an authenticated socket and a persisted device pair.
export const ICE_PROFILE = "ice-quic-mux-v1";
export const FIXED_PROFILE = "fixed-quic-mux-v1";
export const PUNCH_VERSION = "nat-punch-v1";
export const PUNCH_SCHEDULE = "ordered-v1";
export const PUNCH_CALIBRATION = "barrier-v1";
export const PUNCH_CONE_POOL = "retained-v1";
export const PUNCH_START = "worker-rtt-v1";
export const DIRECT_ORDER = "ice-first-v1";
export const PEER_RELAY_VERSION = "peer-relay-v1";
const ipv4 = value => typeof value==='string' && /^(?:\d{1,3}\.){3}\d{1,3}$/.test(value) && value.split('.').every(v=>Number(v)<=255) && value!=='0.0.0.0' && Number(value.split('.')[0])<224;
const integer = (v,lo,hi) => Number.isSafeInteger(v) && v>=lo && v<=hi;
export function validPunch(p) {
  if (!p || JSON.stringify(p).length>4096) return false;
  if (p.trial!==undefined && (!['calibrate','calibrated','ready','go','start_probe','start_ready'].includes(p.kind) || !integer(p.trial,1,3))) return false;
  if (p.kind==='offer') {
    const c=p.config;
    const duration=v=>typeof v==='string' && /^(?:\d+(?:\.\d+)?)(?:ms|s)$/.test(v) ? parseFloat(v)*(v.endsWith('ms')?1:1000) : NaN;
    return /^[a-f0-9]{64}$/.test(p.nonce??'') && (p.mode===undefined || p.mode==='disabled') && (p.pool_prediction===undefined || typeof p.pool_prediction==='boolean') && (p.model_reuse===undefined || typeof p.model_reuse==='boolean') && validNATPlan({snapshot:p.snapshot,addresses:[]}) && c && integer(c.sockets,1,64) && integer(c.scan_width,1,256) && integer(c.dual_sockets,1,64) && integer(c.dual_retry_sockets,c.dual_sockets,64) && duration(c.timeout)>=1000 && duration(c.timeout)<=30000 && duration(c.round_timeout)>=500 && duration(c.round_timeout)<=duration(c.timeout);
  }
  if (['abort','ice_start','reserve','reserved'].includes(p.kind)) return p.round===undefined;
  if (!integer(p.round,1,6)) return false;
  if (['start_probe','start_ready'].includes(p.kind)) return integer(p.trial,1,3) && /^[a-f0-9]{64}$/.test(p.nonce??'') &&
    (p.kind==='start_probe' ? p.rtt_ms===undefined : integer(p.rtt_ms,1,10000));
  if (p.kind==='pool_select') return p.round>=4 && p.trial===undefined && validPunch({...p,kind:'ready'}) && p.plan.sockets===1 && p.plan.width===1 && p.plan.target===p.plan.port;
  if (p.kind==='calibrate') return integer(p.trial,1,3) && p.result===undefined;
  if (p.kind==='calibrated') return integer(p.trial,1,3) && ['ok','retry','refresh','exhausted'].includes(p.result) && ['single','fixed','next','pool'].includes(p.mode) && (p.result==='ok' ? validPunch({...p,kind:'ready'}) : p.plan===undefined);
  if (p.kind==='model') return validNATPlan({snapshot:p.snapshot,addresses:[]});
  if (p.kind==='go') return true;
  if (p.kind==='failed') return p.result===undefined || p.result==='unreachable' || p.round<=3 && p.result==='refresh';
  const v=p.plan;
  return p.kind==='ready' && ['single','fixed','next','pool'].includes(p.mode) && !!v && ipv4(v.ip) && integer(v.port,1,65535) && integer(v.target,1,65535) && integer(v.width,1,256) && v.target+v.width-1<=65535 && integer(v.sockets,1,64);
}
// Keep the cone's last actual mapping separate from its hypothetical exit IP.
const samePunchPlan=(a,b)=>['ip','port','target','width','sockets'].every(k=>a?.[k]===b?.[k]);
const reusePunchModels=both=>both.every(list=>list.some(v=>v.kind==='offer' && v.model_reuse===true));
// Model updates supersede the offer only from their own round onward.
function punchModel(list,round) {
  return list.filter(v=>v.kind==='model' && v.round<=round).sort((a,b)=>b.round-a.round)[0]?.snapshot ?? list.find(v=>v.kind==='offer')?.snapshot;
}
function conePoolState(both, round, collectExits) {
  if (both.some(list=>list.some(v=>v.kind==='abort'))) return null;
  for(let r=1;r<round;r++) {
    if (!both.every(list=>list.some(v=>v.kind==='failed' && v.round===r && v.result==='unreachable')) ||
        !both.some(list=>list.some(v=>v.kind==='go' && v.round===r))) return null;
  }
  const models=both.map(list=>{
    const model=punchModel(list,3);
    if (!collectExits || model?.mapping_behavior!=='endpoint_independent') return model;
    let exits=model.ip_evidence ?? (model.public_ip ? [{ip:model.public_ip,ports:1,trend:'unknown'}] : []);
    for (const p of list) {
      if (p.kind!=='calibrated' || p.result!=='ok' || p.round>3) continue;
      const ip=p.plan.ip;
      const entry=exits.find(e=>e.ip===ip) ?? {ip,ports:1,trend:'unknown'};
      exits=[entry,...exits.filter(e=>e.ip!==ip).slice(0,23)];
    }
    return {...model,ip_evidence:exits};
  });
  const eligible=s=>s?.status==='complete' && s.mapping_behavior==='endpoint_independent' && s.no_pat==='suspected' && s.port_preservation==='preserved' &&
    s.ip_evidence?.length>=2 && s.ip_evidence.every(e=>e.ports===1 && ['stable','unknown'].includes(e.trend)) &&
    (collectExits && s.cache_until ? Date.now()<s.cache_until :
      !s.probed_at || Number.isFinite(Date.parse(s.probed_at)) && Date.now()-Date.parse(s.probed_at)<300_000);
  const cone=models.findIndex(eligible), symmetric=models[1-cone];
  if (cone<0 || symmetric?.status!=='complete' || symmetric.type!=='symmetric' || symmetric.mapping_behavior!=='endpoint_dependent') return null;
  const go=both.flat().find(v=>v.kind==='go' && v.round===3);
  const results=both.map(list=>list.find(v=>v.kind==='calibrated' && v.round===3 && v.trial===go.trial));
  if (!results.every(v=>v?.result==='ok' && ['single','pool'].includes(v.mode)) || results[0].mode!==results[1].mode) return null;
  const original=results[cone].plan, selection=both[cone].find(v=>v.kind==='pool_select' && v.round===round);
  if (original.sockets!==1 || original.width!==1 || original.port!==original.target) return null;
  return {cone,model:models[cone],original,selection,mode:results[cone].mode};
}
function validIPEvidence(entries) {
  if (!Array.isArray(entries) || entries.length<2 || entries.length>24) return false;
  const seen=new Set();
  return entries.every(e=>{
    if (!e || !ipv4(e.ip) || seen.has(e.ip)) return false;
    seen.add(e.ip);
    return integer(e.targets,1,16) && integer(e.ports,1,48) && ['unknown','stable','incremental','decremental','irregular'].includes(e.trend) &&
      (e.step===undefined || integer(e.step,1,1024)) &&
      (!['incremental','decremental'].includes(e.trend) || e.targets>=3 && e.ports>=3) &&
      (e.step===undefined || ['incremental','decremental'].includes(e.trend));
  });
}
export function validNATPlan(plan) {
  if (!plan || JSON.stringify(plan).length > 4096 || !plan.snapshot || !Array.isArray(plan.addresses) || plan.addresses.length > 8) return false;
  const s=plan.snapshot;
  return ['insufficient','probing','complete','expired','not_applicable'].includes(s.status) &&
    ['unknown','open','firewall','full_cone','restricted_cone','port_restricted_cone','symmetric','endpoint_independent','address_pool'].includes(s.type) &&
    ['unknown','stable','incremental','decremental','predictable_incremental','predictable_decremental','irregular','unverified'].includes(s.predictability) &&
    (s.ip_evidence===undefined || validIPEvidence(s.ip_evidence)) &&
    (s.type!=='address_pool' && s.predictability!=='unverified' || s.ip_evidence!==undefined) &&
    (s.mapping_behavior===undefined || ['unknown','endpoint_independent','endpoint_dependent'].includes(s.mapping_behavior)) &&
    (s.filtering_behavior===undefined || ['unknown','endpoint_independent','address_dependent','address_port_dependent'].includes(s.filtering_behavior)) &&
    (s.port_preservation===undefined || ['unknown','preserved','translated','mixed'].includes(s.port_preservation)) &&
    (s.no_pat===undefined || ['unknown','suspected','not_detected','not_applicable'].includes(s.no_pat)) &&
    Number.isSafeInteger(s.samples) && s.samples>=0 && s.samples<=64 &&
    (s.port_step===undefined || integer(s.port_step,0,65535)) &&
    (s.last_mapping_port===undefined || integer(s.last_mapping_port,1,65535)) &&
    (s.public_ip===undefined || ipv4(s.public_ip)) &&
    (s.cache_until===undefined || integer(s.cache_until,1,Number.MAX_SAFE_INTEGER) &&
      typeof s.probed_at==='string' && s.cache_until>Date.parse(s.probed_at) && s.cache_until<=Date.parse(s.probed_at)+MAX_NAT_CACHE_TTL_SECONDS*1000) &&
    (s.allocation_scope===undefined || ['unknown','same_socket','cross_socket'].includes(s.allocation_scope)) &&
    (s.reason===undefined || typeof s.reason==='string' && s.reason.length<=256) &&
    plan.addresses.every(a=>typeof a==='string' && /^(?:\d{1,3}\.){3}\d{1,3}:[1-9]\d{0,4}$/.test(a) && a.split(':')[0].split('.').every(p=>Number(p)<=255) && Number(a.split(':')[1])<=65535);
}
// Renewals arrive every five minutes; keep a full five-minute grace window.
const LEASE_MS = 10 * 60_000;
const OFFLINE_RETENTION_MS = 24 * 60 * 60 * 1000;
// Keep an authenticated transport generation resumable for one lease after a
// signaling socket disappears. The data plane is independent from the
// WebSocket, so a short-lived control-plane outage must not force ICE again.
const SIGNAL_RESUME_GRACE_MS = LEASE_MS;
const MAX_CANDIDATES = 64;
export const VOICE_MEMBER_LIMIT = 8;
const send = (ws, value) => { try { ws.send(JSON.stringify(value)); } catch {} };
const fault = (ws, code, message, request = {}) => send(ws, { type: "error", code, message, request_id: request.request_id, transport_id: request.transport_id, transport_generation:request.transport_generation??request.expected_generation });
const liveRecord = record => !!record?.online && (record.local_management || record.lease_until > Date.now());
const same = (a, b) => JSON.stringify(a) === JSON.stringify(b);
const pairKey = (a, b) => JSON.stringify([a, b].sort());
export const RELAY_POLICY = "udp-tcp-tls-v1";
const orderedPhases = ["direct", "relay_udp", "relay_tcp_80", "relay_tcp", "relay_tls_443", "relay_tls"];
const compatiblePhases = ["direct", "relay_udp", "relay_tls", "relay_tls_443"];
const relayTypes = new Set(["udp", "tcp_80", "tcp", "tls_443", "tls"]);
const ALL_PAIRS = "all-pairs-v1";
export const RELAY_ONLY_POLICY = "relay-only-v1";
export const HOLE_VERSION = "hole-relay-v1";
export function deviceRelayPlan(a,b,aDevice,bDevice) {
  const out=[], seen=new Set();
  for (const [i,j] of relayPairs(a,b)) {
    if (a[i]==='hole' || b[j]==='hole') {
      for (const device of [a[i]==='hole'?aDevice:'',b[j]==='hole'?bDevice:''].filter(Boolean).sort())
        if (!seen.has(device)) {seen.add(device);out.push({device,a:'hole',b:'hole'});}
    } else out.push({a:i<0?'relay_wait':relayPhase(i+1,a),b:j<0?'relay_wait':relayPhase(j+1,b)});
  } return out;
}
const randomHex=n=>[...crypto.getRandomValues(new Uint8Array(n))].map(v=>v.toString(16).padStart(2,'0')).join('');

export function validFixedEndpoint(value) {
  if (typeof value !== "string" || value.length > 320 || /\s/.test(value)) return false;
  const match = /^(\[[0-9a-fA-F:.]+\]|[A-Za-z0-9.-]+):([0-9]+)$/.exec(value);
  if (!match || Number(match[2]) < 1 || Number(match[2]) > 65535) return false;
  const host = match[1];
  if (host.startsWith('[')) {
    try { const ip = new URL(`http://${host}/`).hostname; return ip !== '[::]' && ip !== '[::ffff:0:0]'; } catch { return false; }
  }
  if (/^[0-9.]+$/.test(host)) {
    const parts = host.split('.');
    return parts.length === 4 && parts.every(p => /^(0|[1-9][0-9]{0,2})$/.test(p) && Number(p) <= 255) && host !== '0.0.0.0';
  }
  return host.replace(/\.$/, '').split('.').every(p => p.length > 0 && p.length <= 63 && /^[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?$/.test(p)) && host.length <= 254;
}

function fixedDirection(record) {
  const listeners = [0, 1].filter(i => record.fixed_endpoints[i]);
  const index = listeners[(record.fixed_direction ?? 0) % listeners.length];
  return {listener_id: index === 0 ? record.a : record.b, dialer_id: index === 0 ? record.b : record.a, fixed_endpoint: record.fixed_endpoints[index]};
}

export function relayPairs(a, b) {
  const pairs = [];
  if (!a.length || !b.length) {
    for (let i = 0; i < Math.max(a.length,b.length); i++) pairs.push(a.length ? [i,-1] : [-1,i]);
    return pairs;
  }
  for (let depth = 0; depth < Math.max(a.length,b.length); depth++) {
    if (depth < a.length && depth < b.length) pairs.push([depth,depth]);
    for (let i = 0; i < depth; i++) {
      if (i < a.length && depth < b.length) pairs.push([i,depth]);
      if (depth < a.length && i < b.length) pairs.push([depth,i]);
    }
  }
  return pairs;
}
export function recordPhase(record, round, index) {
  if (!round) return "direct";
  if (record.hole_version) return record.relay_plan[round-1]?.[index===0?'a':'b'] ?? '';
  if (record.relay_pairing !== ALL_PAIRS) return relayPhase(round,record.relay_orders[index]);
  const pair = relayPairs(...record.relay_orders)[round-1];
  if (!pair) return "";
  return pair[index] < 0 ? "relay_wait" : relayPhase(pair[index]+1,record.relay_orders[index]);
}

function maxRelayRound(record) {
  if (record.hole_version) return record.relay_plan.length;
  return record.relay_pairing === ALL_PAIRS ? relayPairs(...record.relay_orders).length : Math.max(...record.relay_orders.map(order => order.length));
}
// A relay-only endpoint cannot participate in relay_wait. Preserve the shared
// round numbering, but skip rounds where its own allocation cannot be gathered.
function usableRelayRound(record, start) {
  const max = maxRelayRound(record);
  for (let round = Math.max(1, start); round <= max; round++) {
    if (record.relay_only.every((only, index) => !only || recordPhase(record, round, index) !== "relay_wait")) return round;
  }
  return 0;
}

function validRelayOrder(value) {
  return Array.isArray(value) && value.length <= 5 && value.every((token, index) => relayTypes.has(token) && value.indexOf(token) === index);
}
function relayPhase(round, order) {
  if (round === 0) return "direct";
  if (round > order.length) return "relay_wait";
  return ({udp:"relay_udp",tcp_80:"relay_tcp_80",tcp:"relay_tcp",tls_443:"relay_tls_443",tls:"relay_tls"})[order[round - 1]];
}

export function iceJoinFields(message) {
  if (message.core_version !== undefined && !versionAtLeast(message.core_version, '0.0.0')) return null;
  if (message.worker_version !== undefined && message.worker_version !== '' && !versionAtLeast(message.worker_version, '0.0.0')) return null;
  if (modernMember(message)) {
    if (typeof message.certificate !== 'string' || message.certificate.length > 4096) return null;
    // Versions define support. The remaining fields are selected wire plans.
    message = { ...message, hole_version: HOLE_VERSION, peer_relay_version: PEER_RELAY_VERSION, live_config: true,
      punch_version: PUNCH_VERSION, direct_order: DIRECT_ORDER, punch_schedule: PUNCH_SCHEDULE,
      punch_calibration: PUNCH_CALIBRATION, punch_cone_pool: PUNCH_CONE_POOL };
  }
  if (message.signal_version !== 2 || !['shared-secret','pake-cpace-v1'].includes(message.auth_mode)) return null;
  if (message.auth_mode === 'pake-cpace-v1' && !modernMember(message)) return null;
  if (!validSessionID(message.runtime_id) || !decimal(message.transport_epoch)) return null;
  if (!Array.isArray(message.transport_profiles) || message.transport_profiles.length > 2 || !message.transport_profiles.every(p => [ICE_PROFILE, FIXED_PROFILE].includes(p))) return null;
  if (message.fixed_endpoint !== undefined && (!validFixedEndpoint(message.fixed_endpoint) || message.relay_only === true || !message.transport_profiles.includes(FIXED_PROFILE))) return null;
  if (!Array.isArray(message.session_versions) || message.session_versions.length > 4 || !message.session_versions.includes(2)) return null;
  if (!/^[a-f0-9]{64}$/.test(message.cert_fingerprint ?? "")) return null;
  if (message.relay_policy !== undefined && message.relay_policy !== RELAY_POLICY) return null;
  if (message.relay_enabled !== undefined && typeof message.relay_enabled !== "boolean") return null;
  if (message.relay_only !== undefined && typeof message.relay_only !== "boolean") return null;
  const hole=message.hole_version===HOLE_VERSION;
  if (message.punch_version!==undefined && message.punch_version!==PUNCH_VERSION) return null;
  if (message.direct_order!==undefined && (message.punch_version!==PUNCH_VERSION || message.direct_order!==DIRECT_ORDER)) return null;
  if (message.punch_schedule!==undefined && (message.punch_version!==PUNCH_VERSION || message.punch_schedule!==PUNCH_SCHEDULE)) return null;
  if (message.punch_calibration!==undefined && (message.punch_calibration!==PUNCH_CALIBRATION || message.punch_schedule!==PUNCH_SCHEDULE || message.direct_order!==DIRECT_ORDER)) return null;
  if (message.punch_cone_pool!==undefined && (message.punch_cone_pool!==PUNCH_CONE_POOL || message.punch_calibration!==PUNCH_CALIBRATION)) return null;
  // Explicit opt-in: older modern clients do not implement coordinated GO.
  if (message.punch_start!==undefined && (message.punch_start!==PUNCH_START || message.punch_calibration!==PUNCH_CALIBRATION)) return null;
  if (message.hole_version!==undefined && !hole) return null;
  if (message.hole_device!==undefined && (!hole || !/^[a-zA-Z0-9._-]{1,128}$/.test(message.hole_device) || message.hole_device===message.device_name)) return null;
  if (message.hole_serve!==undefined && (!hole || !message.fixed_endpoint || message.hole_serve.enabled!==true || !Number.isSafeInteger(message.hole_serve.max_pairs) || message.hole_serve.max_pairs<1 || message.hole_serve.max_pairs>128 || !Number.isSafeInteger(message.hole_serve.bandwidth_mbps) || message.hole_serve.bandwidth_mbps<0)) return null;
  if (message.relay_only===true && ((!hole && (message.relay_enabled===false || message.relay_order?.length===0)) || !message.transport_profiles.includes(ICE_PROFILE))) return null;
  if (message.relay_enabled === false && message.relay_order === undefined) return null;
  if (message.relay_order!==undefined && !(hole ? Array.isArray(message.relay_order) && message.relay_order.length<=6 && message.relay_order.every((t,i)=>(t==='hole'?!!message.hole_device:relayTypes.has(t)) && message.relay_order.indexOf(t)===i) : validRelayOrder(message.relay_order))) return null;
  if (message.relay_pairing !== undefined && (message.relay_pairing !== ALL_PAIRS || message.relay_order === undefined)) return null;
  const relayEnabled = message.relay_enabled ?? true;
  if (message.voice !== undefined && typeof message.voice !== "boolean") return null;
  if (message.voice_group !== undefined && message.voice_group !== '' && (typeof message.voice_group !== 'string' || !/^[a-f0-9]{64}$/.test(message.voice_group) || message.live_config !== true)) return null;
  if (message.voice_server !== undefined && message.voice_server !== '' && (typeof message.voice_server !== 'string' || !/^[a-zA-Z0-9._-]{1,128}$/.test(message.voice_server) || !message.voice_group || message.live_config !== true)) return null;
  if (message.voice_forward_only !== undefined && (typeof message.voice_forward_only !== 'boolean' || (message.voice_forward_only && (!message.voice_server || message.voice_server !== message.device_name)))) return null;
  if (message.live_config !== undefined && typeof message.live_config !== "boolean") return null;
  if (message.peer_relay_version !== undefined && message.peer_relay_version !== PEER_RELAY_VERSION) return null;
  if (message.path_upgrade !== undefined && typeof message.path_upgrade !== 'boolean') return null;
  if (message.parallel_start !== undefined && typeof message.parallel_start !== 'boolean') return null;
  if (message.pair_cache_version !== undefined && message.pair_cache_version !== PAIR_CACHE_VERSION) return null;
  return { ...(message.pair_cache_version ? {pair_cache_version:PAIR_CACHE_VERSION} : {}), parallel_start: message.parallel_start === true, path_upgrade: message.path_upgrade === true, ...(message.core_version ? { core_version: message.core_version, certificate: message.certificate, worker_version: message.worker_version ?? '' } : {}), peer_relay_version: message.peer_relay_version ?? "", live_config: message.live_config === true, ...(message.punch_start?{punch_start:PUNCH_START}:{}), ...(message.punch_cone_pool?{punch_cone_pool:PUNCH_CONE_POOL}:{}), ...(message.punch_calibration?{punch_calibration:PUNCH_CALIBRATION}:{}), ...(message.direct_order?{direct_order:DIRECT_ORDER}:{}), ...(message.punch_schedule?{punch_schedule:PUNCH_SCHEDULE}:{}), ...(message.punch_version?{punch_version:PUNCH_VERSION}:{}), ...(hole?{hole_version:HOLE_VERSION,hole_device:message.hole_device??"",hole_serve:message.hole_serve??null}:{}), signal_version: 2, auth_mode: message.auth_mode, runtime_id: message.runtime_id, transport_epoch: message.transport_epoch, transport_profiles: [...new Set(message.transport_profiles)], session_versions: [2], voice: message.voice === true, relay_only: message.relay_only === true, fixed_endpoint: message.fixed_endpoint ?? "", relay_policy: message.relay_policy ?? "", relay_pairing: message.relay_pairing ?? "", ...(message.relay_order === undefined ? {} : {relay_order:relayEnabled ? [...message.relay_order] : hole ? message.relay_order.filter(t=>t==='hole') : []}) };
}
export function negotiateProfile(left, right) {
  if (left.auth_mode !== right.auth_mode) return null;
  if (modernMember(left) !== modernMember(right)) return null;
  const a = left.transport_profiles ?? [];
  const b = right.transport_profiles ?? [];
  if (left.fixed_endpoint || right.fixed_endpoint) {
    return !left.relay_only && !right.relay_only && a.includes(FIXED_PROFILE) && b.includes(FIXED_PROFILE) ? FIXED_PROFILE : null;
  }
  if (a.includes(ICE_PROFILE) && b.includes(ICE_PROFILE)) return ICE_PROFILE;
  if (left.relay_only || right.relay_only) return null;
  return null;
}

export class RoomICE {
  constructor(room, state, env = {}) {
    this.room = room; this.state = state; this.env = env;
    this.cache = new NATCache(state.storage, env);
    this.pairs = new PairCache(state.storage);
    this.records = new Map(); this.loaded = false; this.roomName = "";
  }
  async init() {
    if (this.loaded) return;
    this.roomName = (await this.state.storage.get("room_name")) ?? "";
    const stored = await this.state.storage.list({ prefix: "transport:" });
    const now = Date.now();
    for (const [key, value] of stored) {
      // An online record is not a TTL cache. Its last topology update may be
      // days old while both hibernating sockets are still healthy.
      if ([ICE_PROFILE, FIXED_PROFILE].includes(value.profile ?? ICE_PROFILE) && (value.online || value.expires_at > now)) this.records.set(value.pair_key, value);
      else await this.state.storage.delete(key);
    }
    this.loaded = true;
  }
  async setRoomName(name) {
    if (!this.roomName && name) { this.roomName = name; await this.state.storage.put("room_name", name); }
  }
  async persist(record, panelChanged = true) {
    if(record[relayParent]) {
      const parent=record[relayParent];
      if(!parent.upgrade?.bootstrap) return;
      parent.upgrade.active=snapshot(record);
      record=parent;
    }
    if (panelChanged) this.room.panelDirty = true;
    await this.state.storage.put(`transport:${record.id}`, record);
  }
  nextGeneration(record) {
    const parent=record[relayParent]??record;
    const latest=[parent.generation,parent.generation_cursor??'0',parent.upgrade?.active.generation??'0'].map(BigInt).reduce((a,b)=>a>b?a:b);
    return parent.generation_cursor=String(latest+1n);
  }
  async scheduleCleanup() {
    let next = this.pairs.deadline(this.cache.deadline(this.room.pendingJoinDeadline()));
    for (const record of this.records.values()) {
      if (!record.online && Number.isFinite(record.expires_at)) next = next === null ? record.expires_at : Math.min(next, record.expires_at);
    }
    const current = await this.state.storage.getAlarm?.();
    if (next !== null && current !== next) await this.state.storage.setAlarm(next);
    else if (next === null && current != null) await this.state.storage.deleteAlarm?.();
  }
  async markOfflineForReconnect(name) {
    let changed = false;
    for (const record of this.records.values()) {
      if (!record.online || (record.a !== name && record.b !== name && record.hole?.device !== name && record.upgrade?.active.hole?.device!==name && record.upgrade?.active.peer_relay?.device!==name)) continue;
      await clearUpgrade(this,record);
      await this.revokeHole(record);
      this.revokePeerRelay(record);
      record.online = false;
      record.expires_at = Date.now() + OFFLINE_RETENTION_MS;
      await this.persist(record);
      changed = true;
    }
    if (changed) await this.scheduleCleanup();
  }
  async expireOffline() {
    this.cache.prune();
    this.pairs.prune();
    const now = Date.now();
    for (const [key, record] of this.records) {
      if (!record.online && record.expires_at <= now) { this.records.delete(key); await this.state.storage.delete(`transport:${record.id}`); }
    }
    await this.scheduleCleanup();
  }
  member(name) { return this.room.members.get(name); }
  hasOnlineTransport(name, member) {
    return [...this.records.values()].some(record => {
      if (!record.online || record.blocked || (record.a !== name && record.b !== name)) return false;
      const index = record.a === name ? 0 : 1;
      return record.runtime?.[index] === member.runtime_id &&
        record.fingerprints?.[index] === member.cert_fingerprint &&
        record.epochs?.[index] === member.transport_epoch;
    });
  }
  async activate(left, right, matches, seen, voice = false) {
    const a = left.member.device_name < right.member.device_name ? left : right;
    const b = a === left ? right : left;
    const key = pairKey(a.member.device_name, b.member.device_name);
    const localManagement = modernMember(a.member) && modernMember(b.member);
    const pathUpgrade = localManagement && a.member.path_upgrade===true && b.member.path_upgrade===true &&
      !a.member.relay_only && !b.member.relay_only && negotiateProfile(a.member,b.member)===ICE_PROFILE;
    const parallelStart=pathUpgrade && a.member.parallel_start===true && b.member.parallel_start===true;
    seen.add(key);
    const mappings = matches.map(m => ({ map_key: JSON.stringify([this.roomName, m.provider_device, m.consumer_device, m.id]), mapping_id: m.id, provider_id: m.provider_device, consumer_id: m.consumer_device, service: m.service, expose: m.consumer_expose })).sort((x, y) => x.map_key.localeCompare(y.map_key));
    let record = this.records.get(key);
    const runtime = [a.member.runtime_id, b.member.runtime_id];
    const fingerprints = [a.member.cert_fingerprint, b.member.cert_fingerprint];
    const epochs = [a.member.transport_epoch, b.member.transport_epoch];
    const relayPolicy = a.member.relay_policy === RELAY_POLICY && b.member.relay_policy === RELAY_POLICY ? RELAY_POLICY : "";
    const roundMode = Array.isArray(a.member.relay_order) && Array.isArray(b.member.relay_order);
    const relayOrders = roundMode ? [a.member.relay_order, b.member.relay_order] : null;
    const pairing = roundMode && a.member.relay_pairing === ALL_PAIRS && b.member.relay_pairing === ALL_PAIRS ? ALL_PAIRS : "";
    const relayOnly = [a.member.relay_only === true, b.member.relay_only === true];
    const relayRequired = relayOnly.some(Boolean);
    const profile = negotiateProfile(a.member, b.member);
    // Mixed ordering cannot share a punch handshake; use ordinary ICE instead.
    const sameDirectOrder=(a.member.direct_order??"")===(b.member.direct_order??"");
    const punchVersion=profile===ICE_PROFILE && !relayRequired && sameDirectOrder && a.member.punch_version===PUNCH_VERSION && b.member.punch_version===PUNCH_VERSION ? PUNCH_VERSION : "";
    const directOrder=punchVersion && a.member.direct_order===DIRECT_ORDER ? DIRECT_ORDER : "";
    const punchSchedule=punchVersion && a.member.punch_schedule===PUNCH_SCHEDULE && b.member.punch_schedule===PUNCH_SCHEDULE ? PUNCH_SCHEDULE : "";
    const punchCalibration=directOrder && punchSchedule && a.member.punch_calibration===PUNCH_CALIBRATION && b.member.punch_calibration===PUNCH_CALIBRATION ? PUNCH_CALIBRATION : "";
    const punchConePool=punchCalibration && a.member.punch_cone_pool===PUNCH_CONE_POOL && b.member.punch_cone_pool===PUNCH_CONE_POOL ? PUNCH_CONE_POOL : "";
    const punchStart=punchCalibration && a.member.punch_start===PUNCH_START && b.member.punch_start===PUNCH_START ? PUNCH_START : "";
    const wantsHole=profile!==FIXED_PROFILE && !!(a.member.hole_device || b.member.hole_device);
    if (wantsHole && (a.member.hole_version!==HOLE_VERSION || b.member.hole_version!==HOLE_VERSION || !roundMode || pairing!==ALL_PAIRS)) {
      for (const entry of [a,b]) fault(entry.ws,'peer_upgrade_required','Hole 中继需要双方更新客户端');
      if (record) {await this.revokeHole(record);record.online=false;await this.persist(record);} return;
    }
    const holeDevices=wantsHole?[a.member.hole_device||'',b.member.hole_device||'']:null;
    if (holeDevices?.some(n=>n===a.member.device_name || n===b.member.device_name)) {
      for (const entry of [a,b]) fault(entry.ws,'invalid_relay_device','中继不能是设备对的任一端');return;
    }
    const relayPlan=wantsHole?deviceRelayPlan(...relayOrders,...holeDevices):null;
    const relaySelectionChanged = record && (!same(record.hole_devices??null,holeDevices) || (roundMode && !same(record.relay_orders,relayOrders)));
    // Once both endpoints confirm direct, relay selection only changes the
    // fallback plan. Pending attempts and active relays still need a new round.
    const keepDirect = record && !record.blocked && !record.upgrade && this.established(record) &&
      [record.a,record.b].every(name=>record.established[name].path_type==='direct');
    const identities=relayPlan?.filter(p=>p.device).map(p=> {
      const m=this.member(p.device)?.member;
      return [p.device,m?.runtime_id??'',m?.transport_epoch??'',m?.fixed_endpoint??'',m?.hole_serve??null];
    })??null;
    // Backup relay availability does not invalidate an authenticated direct
    // path (or a path through another relay). Only the selected Hole matters.
    const selectedHole=record?.hole??record?.upgrade?.active.hole;
    const holeIdentity = values => values?.find(([device])=>device===selectedHole?.device) ?? null;
    let selectedHoleChanged = selectedHole && !same(holeIdentity(record.hole_identities),holeIdentity(identities));
    if(selectedHoleChanged && record.upgrade?.bootstrap && same(record.runtime,runtime) && same(record.epochs,epochs)) {
      if(!record.upgrade.committed) {
        const relay=activeRecord(record);
        relay[relayParent]=record;
        relay.generation=this.nextGeneration(relay);relay.ice={};relay.established={};
        await this.prepareHole(relay);
        record.upgrade.active=snapshot(relay);
      }
      selectedHoleChanged=false;
    }
    const fixedEndpoints = [a.member.fixed_endpoint || "", b.member.fixed_endpoint || ""];
    const liveConfig = a.member.live_config === true && b.member.live_config === true;
    const peerRelay = profile===ICE_PROFILE && !relayRequired && pairing===ALL_PAIRS &&
      [a,b].every(e=>e.member.peer_relay_version===PEER_RELAY_VERSION);
    const voiceGroup = voice ? a.member.voice_group ?? '' : '';
    const voiceServer = voice ? a.member.voice_server ?? '' : '';
    const voiceChanged = record && (record.voice !== voice || (record.voice_group ?? '') !== voiceGroup || (record.voice_server ?? '') !== voiceServer);
    const voiceRevision = !record ? "1" : String(BigInt(record.voice_revision ?? "1") + (voiceChanged ? 1n : 0n));
    let changed = false;
    let resetPath = false;
    if (!record) {
      if (this.records.size >= 128) { fault(a.ws, "transport_limit", "房间传输记录达到上限"); fault(b.ws, "transport_limit", "房间传输记录达到上限"); return; }
      record = { id: crypto.randomUUID(), pair_key: key, a: a.member.device_name, b: b.member.device_name, generation: "1", phase: "direct", round: 0, round_mode: roundMode, relay_orders: relayOrders, runtime, fingerprints, epochs, mappings, voice, ice: {}, retry: 0 };
      changed = true;
      resetPath = true;
    } else if ((record.punch_start??"")!==punchStart || (record.parallel_start??false)!==parallelStart || (record.path_upgrade??false)!==pathUpgrade || (record.punch_cone_pool??"")!==punchConePool || (record.live_config ?? false) !== liveConfig || (record.punch_calibration??"")!==punchCalibration || (record.direct_order??"")!==directOrder || (record.punch_schedule??"")!==punchSchedule || (record.punch_version??"")!==punchVersion || (record.hole && !localManagement && record.lease_until<=Date.now()) || (relaySelectionChanged && !keepDirect) || selectedHoleChanged || (record.profile ?? ICE_PROFILE) !== profile || !same(record.fixed_endpoints ?? ["", ""], fixedEndpoints) || (voiceChanged && !liveConfig) || !same(record.runtime, runtime) || !same(record.fingerprints, fingerprints) || !same(record.epochs, epochs) || !same(record.relay_only ?? [false,false], relayOnly) || (record.relay_policy ?? "") !== relayPolicy || (record.round_mode ?? false) !== roundMode || (record.relay_pairing ?? "") !== pairing) {
      record.generation = this.nextGeneration(record); record.phase = "direct"; record.round = 0; record.ice = {}; record.retry = 0;
      record.runtime = runtime; record.fingerprints = fingerprints; record.epochs = epochs; record.blocked = null; record.voice = voice; changed = true;
      resetPath = true;
    } else if (!record.online) {
      // A short signaling outage leaves the authenticated data path usable.
      // Resume it only while the same runtime, certificate and network epoch
      // are still declared, and never revive a generation that was blocked by
      // an identity or protocol failure.
      const resumable = !record.blocked && (localManagement || (record.lease_until > Date.now() && Number.isFinite(record.resume_until) && record.resume_until > Date.now()));
      if (resumable) {
        record.resume_until = 0;
        changed = true;
      } else {
        record.generation = this.nextGeneration(record);
        record.phase = "direct"; record.round = 0; record.ice = {}; record.retry = 0;
        record.blocked = null;
        changed = true;
        resetPath = true;
      }
    }
    if (!same(record.mappings, mappings)) changed = true;
    if (relaySelectionChanged) {
      changed = true;
      // TURN rounds can also nominate direct candidates. Their old round
      // index must not select a relay from the replacement fallback plan.
      if (keepDirect && !resetPath) {record.phase='direct';record.round=0;record.direct_stage='ice';}
    }
    if (!same(record.hole_identities??null,identities)) changed = true;
    if (record.peer_relay && !peerRelay) {
      this.revokePeerRelay(record);
      record.generation=this.nextGeneration(record);
      record.round=0;record.phase='direct';record.ice={};resetPath=true;changed=true;
    }
    if (voiceChanged) changed = true;
    record.local_management = localManagement;
    record.path_upgrade = pathUpgrade && profile===ICE_PROFILE && !relayRequired;
    record.parallel_start = parallelStart;
    record.core_versions = [a.member.core_version ?? '', b.member.core_version ?? ''];
    record.room_control = false;
    record.live_config = liveConfig;
    record.voice_revision = voiceRevision;
    record.voice_group = voiceGroup;
    record.voice_server = voiceServer;
    if (!record.online) changed = true;
    if (resetPath) await clearUpgrade(this,record);
    if (resetPath) await this.revokeHole(record);
    if (resetPath) this.revokePeerRelay(record);
    record.peer_relay_enabled = peerRelay;
    record.hole_version=wantsHole?HOLE_VERSION:'';
    record.hole_devices=holeDevices;record.hole_identities=identities;record.relay_plan=relayPlan;
    record.relay_policy = relayPolicy;
    record.round_mode = roundMode;
    record.round = roundMode ? (record.round ?? 0) : 0;
    record.relay_orders = relayOrders;
    record.relay_pairing = pairing;
    record.relay_only = relayOnly;
    record.relay_required = relayRequired;
    record.profile = profile;
    const pairChanged = this.pairs.configure(record, a, b);
    if (pairChanged) changed = true;
    if (pairChanged && !resetPath && record.phase==='direct' && record.direct_stage==='ice' &&
        !Object.keys(record.ice ?? {}).length && !this.established(record)) {
      record.generation=this.nextGeneration(record); record.ice={}; record.established={}; resetPath=true;
      await clearUpgrade(this,record); await this.revokeHole(record); this.revokePeerRelay(record);
    }
    record.punch_version = punchVersion;
    record.direct_order = directOrder;
    record.punch_schedule = punchSchedule;
    record.punch_calibration = punchCalibration;
    record.punch_cone_pool = punchConePool;
    record.punch_start = punchStart;
    record.fixed_endpoints = fixedEndpoints;
    if (resetPath) {
      record.manual_probe = false;
      record.direct_stage = 'ice';
      record.direct_failures = 0;
      record.fixed_direction = 0;
      record.round = roundMode && relayRequired ? usableRelayRound(record, 1) : 0;
      record.phase = relayRequired ? "relay_udp" : "direct";
      record.retry_after_ms = 0;
    }
    record.mappings = mappings; record.voice = voice; record.online = true; record.resume_until = 0; record.lease_until = record.local_management ? 0 : Date.now() + LEASE_MS;
    if (resetPath) this.pairs.start(record);
    this.records.set(key, record);
    // Reconcile also runs after hibernation and before live mapping updates.
    // Refresh the route before persisting or replaying it to either endpoint.
    this.grantPeerRelay(record);
    grantUpgradeActive(this,record);
    if (wantsHole && !record.upgrade && !record.peer_relay && (resetPath || !record.hole)) await this.prepareHole(record);
    if(resetPath && record.direct_stage !== 'pair') await startParallel(this,record);
    if (changed) { record.expires_at = Date.now() + OFFLINE_RETENTION_MS; await this.persist(record); }
    if (changed) { this.notify(record, a.member.device_name, true); this.notify(record, b.member.device_name, true); }
  }
  async revokeHole(record) {
    if (!record.hole) return;
    const relay=this.member(record.hole.device);
    if (relay) send(relay.ws,{type:'hole_revoke',...(record.local_management?{worker_version:WORKER_VERSION}:{}),transport_id:record.id,transport_generation:record.hole.generation});
    record.hole=null;
  }
  revokePeerRelay(record) {
    const grant=record.peer_relay;
    if (grant) {
      const relay=this.member(grant.device);
      if (relay) send(relay.ws,{type:'peer_relay_revoke',peer_relay:grant});
    }
    record.peer_relay=null;
  }
  directLink(a,b) {
    const r=this.records.get(pairKey(a,b));
    if (!liveRecord(r) || r.peer_relay || r.hole) return null;
    for (const [i,name] of [r.a,r.b].entries()) {
      const m=this.member(name)?.member, proof=r.established?.[name];
      if (!m || m.peer_relay_version!==PEER_RELAY_VERSION || m.runtime_id!==r.runtime[i] || m.transport_epoch!==r.epochs[i] ||
          proof?.generation!==r.generation || !['direct','fixed'].includes(proof.path_type)) return null;
    }
    return {id:r.id,generation:r.generation};
  }
  peerRelayCandidate(record) {
    if (!record.peer_relay_enabled) return false;
    for (const device of [...this.room.members.keys()].sort()) {
      if (device===record.a || device===record.b) continue;
      const relay=this.member(device)?.member;
      if (record.local_management && !modernMember(relay)) continue;
      if (relay?.peer_relay_version!==PEER_RELAY_VERSION || relay.relay_only) continue;
      if ([...this.records.values()].filter(r=>liveRecord(r) && (r.peer_relay?.device===device || r.upgrade?.active.peer_relay?.device===device)).length>=8) continue;
      const links=[this.directLink(record.a,device),this.directLink(record.b,device)];
      if (links.some(link=>!link)) continue;
      return {device,runtime:relay.runtime_id,links};
    }
    return false;
  }
  preparePeerRelay(record) {
    const candidate=this.peerRelayCandidate(record);
    if(!candidate) return false;
    record.peer_relay={route:randomHex(16),...candidate,devices:[record.a,record.b],runtimes:record.runtime,
      transport_id:record.id,generation:record.generation,lease_until:String(record.lease_until),local_management:record.local_management===true};
    this.grantPeerRelay(record);return true;
  }
  grantPeerRelay(record) {
    const g=record.peer_relay, relay=g&&this.member(g.device);
    if (!g || !liveRecord(record)) return;
    g.lease_until=String(record.lease_until);
    if (relay?.member.runtime_id!==g.runtime) return;
    send(relay.ws,{type:'peer_relay_grant',...(record.local_management?{worker_version:WORKER_VERSION}:{}),peer_relay_version:PEER_RELAY_VERSION,transport_id:record.id,
      transport_generation:record.generation,peer_relay:g,member_declarations:[record.a,record.b].map(name=>this.member(name)?.member.declaration).filter(Boolean)});
  }
  async prepareHole(record) {
    await this.revokeHole(record);
    const device=record.relay_plan?.[record.round-1]?.device;
    if (!device || !record.online) return;
    const relay=this.member(device)?.member;
    const unavailable=(reason,code='hole_unavailable')=>{record.hole={device,error:reason,error_code:code,generation:record.generation};};
    if (relay && relay.hole_version!==HOLE_VERSION) {unavailable('中继设备需要升级客户端','peer_upgrade_required');return;}
    if (record.local_management && relay && !modernMember(relay)) {unavailable('中继软件版本不兼容','peer_upgrade_required');return;}
    if (!relay?.hole_serve?.enabled || !relay.fixed_endpoint) {unavailable('中继设备暂未在线或未开启服务');return;}
    const count=[...this.records.values()].filter(r=>r!==record && liveRecord(r) && r.hole?.device===device && !r.hole.error).length;
    if (!record.local_management && count>=relay.hole_serve.max_pairs) {unavailable('中继设备容量已满');return;}
    record.hole={device,endpoint:relay.fixed_endpoint,relay_runtime:relay.runtime_id,relay_epoch:relay.transport_epoch,
      route:randomHex(16),...(this.room.authMode==='pake-cpace-v1'?{auth_mode:'pake-cpace-v1'}:{keys:[randomHex(32),randomHex(32)]}),generation:record.generation,
      devices:[record.a,record.b],runtimes:record.runtime,epochs:record.epochs,local_management:record.local_management===true};
    this.grantHole(record);
  }
  grantHole(record) {
    const h=record.hole,relay=h&&this.member(h.device);
    if (!liveRecord(record) || !h || h.error || !relay || !relay.member.hole_serve?.enabled || relay.member.runtime_id!==h.relay_runtime || relay.member.transport_epoch!==h.relay_epoch || relay.member.fixed_endpoint!==h.endpoint) return;
    send(relay.ws,{type:'hole_grant',...(record.local_management?{worker_version:WORKER_VERSION}:{}),hole_version:HOLE_VERSION,transport_id:record.id,transport_generation:record.generation,
      runtime_id:h.relay_runtime,transport_epoch:h.relay_epoch,lease_until:String(record.lease_until),hole:h,
      member_declarations:[record.a,record.b].map(name=>this.member(name)?.member.declaration).filter(Boolean)});
  }
  notify(record, name, replay = false) {
    record=record[relayParent]??record;
    if (record.local_management && !record.room_control && !this.established(record) && !this.bothDirect(record)) {
      for (const device of [record.a, record.b]) {
        const entry = this.member(device);
        if (entry) send(entry.ws, {type:'room_wake', transport_id:record.id, transport_generation:record.generation});
      }
      return;
    }
    const own = this.member(name); if (!own) return;
    const ready=this.ready(record,name);
    const notice=this.cache.notice(record,own.ws);
    if (notice) ready.nat_cache=notice;
    const pairNotice=this.pairs.notice(record,own.ws,name);
    if (pairNotice) ready.pair_cache=pairNotice;
    if(record.upgrade?.bootstrap) {
      ready.parallel_relay=this.ready(activeRecord(record),name);
      if (own.member.auth_mode === 'pake-cpace-v1') {
        // PAKE clients inherit these fields from the primary branch.
        delete ready.parallel_relay.mappings;
        delete ready.parallel_relay.peer_declaration;
      }
    }
    send(own.ws,ready);
    if(replay && record.profile!==FIXED_PROFILE) {
      this.replayICE(record,name,own.ws);
      if(record.upgrade?.bootstrap) this.replayICE(activeRecord(record),name,own.ws);
    }
  }
  ready(record,name) {
    const index = name === record.a ? 0 : 1;
    const peerName = index === 0 ? record.b : record.a;
    const fixed = record.profile === FIXED_PROFILE;
    const direction = fixed ? fixedDirection(record) : {};
    const phase = record.peer_relay ? 'peer_relay' : fixed ? "fixed" : record.round_mode ? recordPhase(record, record.round ?? 0, index) : record.phase;
    const ready = { type: "transport_ready", transport_id: record.id, transport_generation: record.generation, profile: record.profile ?? ICE_PROFILE, session_version: 2, phase, relay_policy: fixed ? "" : record.relay_policy ?? "", peer_device: peerName, peer_runtime_id: record.runtime[1-index], peer_fingerprint: record.fingerprints[1-index], runtime_id: record.runtime[index], initiator_id: fixed ? direction.dialer_id : record.a, ...direction, mappings: record.mappings, voice: record.voice === true, live_config: record.live_config === true, voice_revision: record.voice_revision ?? "1", lease_until: String(record.lease_until), retry_after_ms: record.retry_after_ms ?? 0 };
    const peer = this.room.registered.get(peerName)?.member;
    if (peer?.declaration) ready.peer_declaration = peer.declaration;
    if (record.hole?.device) ready.relay_declaration = this.room.registered.get(record.hole.device)?.member.declaration;
    if (peer?.runtime_id === ready.peer_runtime_id && peer.platform) ready.peer_platform = peer.platform;
    if (record.local_management) Object.assign(ready, {core_version:record.core_versions[index],peer_core_version:record.core_versions[1-index],worker_version:WORKER_VERSION,room_control:record.room_control===true});
    if (record.voice_group) ready.voice_group = record.voice_group;
    if (record.voice_server) ready.voice_server = record.voice_server;
    if (record.punch_version) ready.punch_version = record.punch_version;
    if (record.manual_probe) ready.manual_probe = true;
    if (record.path_upgrade) ready.path_upgrade = true;
    if (record.parallel_start) ready.parallel_start = true;
    if (record.upgrade) Object.assign(ready,{upgrade_probe:true,upgrade_idle:record.upgrade.idle===true,upgrade_commit:record.upgrade.committed===true});
    if (record.peer_relay) Object.assign(ready,{peer_relay_version:PEER_RELAY_VERSION,peer_relay:record.peer_relay});
    if (record.direct_order) Object.assign(ready,{direct_order:record.direct_order,direct_stage:record.direct_stage??'ice'});
    if (record.direct_stage==='pair') ready.direct_stage='pair';
    if (record.punch_schedule) ready.punch_schedule = record.punch_schedule;
    if (record.punch_calibration) ready.punch_calibration = record.punch_calibration;
    if (record.punch_start) ready.punch_start = record.punch_start;
    if (record.punch_calibration===PUNCH_CALIBRATION && record.punch_schedule===PUNCH_SCHEDULE) ready.punch_model_reuse = true;
    if (record.punch_cone_pool) ready.punch_cone_pool = record.punch_cone_pool;
    if (record.hole_version) Object.assign(ready,{hole_version:HOLE_VERSION,hole_device:record.hole_devices[index],peer_hole_device:record.hole_devices[1-index],relay_plan:record.relay_plan,hole:record.hole});
    if (!fixed && record.round_mode) Object.assign(ready, {relay_round:record.round ?? 0,relay_order:record.relay_orders[index],peer_relay_order:record.relay_orders[1-index]});
    if (!fixed && record.relay_pairing) ready.relay_pairing = record.relay_pairing;
    Object.assign(ready, {relay_only_policy:RELAY_ONLY_POLICY, relay_required:record.relay_required === true,
      relay_only:record.relay_only?.[index] === true, peer_relay_only:record.relay_only?.[1-index] === true});
    return ready;
  }
  replayICE(record,name,ws) {
      const peerName=record.a===name?record.b:record.a;
      const cached = record.ice[peerName]; if (!cached) return;
      const common = { transport_id: record.id, transport_generation: record.generation, peer_device: peerName };
      if (cached.pair_ready) send(ws, withProof(cached,{...common,type:'pair_cache',pair:cached.pair_ready}));
      if (cached.description) send(ws, withProof(cached,{ ...common, type: "ice_description", ...cached.description }));
      for (const candidate of cached.candidates ?? []) send(ws, withProof(cached,{ ...common, type: "ice_candidate", candidate }));
      if (cached.end) send(ws, withProof(cached,{ ...common, type: "ice_candidate", end_of_candidates: true }));
      // Relative start delays are valid only for the original live broadcast.
      // Replaying GO after reconnect would restart an already elapsed window.
      for (const punch of cached.punch ?? []) {
        if (record.punch_start && ['start_probe','start_ready','go'].includes(punch.kind)) continue;
        send(ws, withProof(cached,{...common,type:'nat_punch',punch}));
      }
      if (cached.nat_status) send(ws, withProof(cached,{...common,type:'nat_status',nat:cached.nat_status}));
  }
  async finish(seen, resumeNames = new Set()) {
    for (const [key, record] of this.records) {
      if (seen.has(key)) continue;
      const a = this.member(record.a), b = this.member(record.b);
      const removed = !!(a && b);
      const wasOnline = record.online;
      // If one signaling member vanished while the pair still has a valid
      // transport identity, retain the generation briefly. A reconnect can
      // then replay the ready message and keep the existing QUIC path.
      if (record.local_management) {
        const declaredA = this.room.registered.get(record.a)?.member, declaredB = this.room.registered.get(record.b)?.member;
        if (!declaredA || !declaredB) {
          await clearUpgrade(this,record);
          await this.revokeHole(record);
          this.revokePeerRelay(record);
          for (const [own, peer] of [[a, record.b], [b, record.a]]) if (own) send(own.ws, {type:'peer_state',peer_device:peer,transport_id:record.id,reason:'revoked'});
          this.records.delete(key);
          this.room.panelDirty = true;
          await this.state.storage.delete(`transport:${record.id}`);
          continue;
        }
        const sameIdentity = a && b && a.member.runtime_id === record.runtime[0] && b.member.runtime_id === record.runtime[1] && a.member.cert_fingerprint === record.fingerprints[0] && b.member.cert_fingerprint === record.fingerprints[1];
        const connected = record.room_control ? this.controlEdge(record) : this.established(record);
        // Delegation alone must not keep an otherwise unused QUIC alive.
        // A direct edge can still carry another live pair's Peer Relay traffic.
        const relayDependency = [...this.records].some(([otherKey, other]) => seen.has(otherKey) &&
          [other.peer_relay, other.upgrade?.active.peer_relay].some(grant =>
            grant?.links?.some(link => link.id === record.id && link.generation === record.generation)));
        if (removed && sameIdentity && connected && relayDependency) {
          const changed = record.mappings.length || record.voice || !record.room_control;
          if (record.voice) record.voice_revision = String(BigInt(record.voice_revision ?? '1') + 1n);
          record.online = true; record.room_control = true; record.mappings = []; record.voice = false;
          if (changed) {await this.persist(record);this.notify(record,record.a);this.notify(record,record.b);}
          continue;
        }
        if (!removed) {
          record.online = false;
          if (wasOnline) {
            record.expires_at = Date.now() + OFFLINE_RETENTION_MS;
            await this.persist(record);
          }
          continue;
        }
      }
      const resumable = !removed && !record.blocked && record.lease_until > Date.now() &&
        (resumeNames.has(record.a) || resumeNames.has(record.b)) &&
        (wasOnline || record.resume_until > Date.now());
      if (record.online || removed) for (const [own, peer] of [[a, record.b], [b, record.a]]) if (own && !resumable) send(own.ws, { type: "peer_state", peer_device: peer, transport_id: record.id, reason: removed ? "mapping_removed" : "peer_offline" });
      if (!resumable) {
        await clearUpgrade(this,record);
        await this.revokeHole(record);
        this.revokePeerRelay(record);
      }
      record.online = false;
      // Retention starts when the peer goes offline, not when it first joined.
      if (wasOnline) {
        record.expires_at = Date.now() + OFFLINE_RETENTION_MS;
        if (resumable) record.resume_until = Date.now() + SIGNAL_RESUME_GRACE_MS;
      }
      if (removed || record.expires_at <= Date.now()) { this.records.delete(key); this.room.panelDirty = true; await this.state.storage.delete(`transport:${record.id}`); }
      else if (wasOnline) await this.persist(record);
    }
    await this.scheduleCleanup();
    await scanPeerUpgrades(this);
  }
  staleJoin(member) {
    if (member.signal_version !== 2) return false;
    for (const record of this.records.values()) {
      const i = member.device_name === record.a ? 0 : member.device_name === record.b ? 1 : -1;
      if (i >= 0 && record.runtime[i] === member.runtime_id && BigInt(member.transport_epoch) < BigInt(record.epochs[i])) return true;
      for (const [device,runtime,epoch] of record.hole_identities??[]) {
        if (device===member.device_name && runtime===member.runtime_id && epoch && BigInt(member.transport_epoch)<BigInt(epoch)) return true;
      }
    }
    return false;
  }
  established(record) {
    return [record.a,record.b].every(name=>record.established?.[name]?.generation===record.generation);
  }
  bothDirect(record) {
    return [record.a,record.b].every(name=>{const ws=this.member(name)?.ws;return ws && !ws.proxy && !ws.closed && (ws.readyState === undefined || ws.readyState === 1);});
  }
  controlEdge(record) {
    const node=this.room.control?.nodes.get(record.a)?.node;
    return node?.neighbours.some(link=>link.peer_id===record.b && link.transport_id===record.id && link.generation===record.generation) && this.room.control.neighbours(record.a).includes(record.b);
  }
  resumePending() {
    for (const record of this.records.values()) if (record.online && record.local_management && !record.room_control && !record.blocked && this.bothDirect(record) && !this.established(record)) {
      this.notify(record,record.a,true);this.notify(record,record.b,true);
    }
  }
  takeRate(ws, limit = 512, prefix = 'ice') {
    const attachment = ws.deserializeAttachment() ?? {};
    const window = Math.floor(Date.now()/10_000);
    const countKey=prefix+'_rate_count',windowKey=prefix+'_rate_window';
    attachment[countKey] = attachment[windowKey] === window ? (attachment[countKey] ?? 0) + 1 : 1;
    attachment[windowKey] = window; ws.serializeAttachment(attachment);
    return attachment[countKey] <= limit;
  }
  async handle(ws, member, message, messageBytes = encoder.encode(JSON.stringify(message)).length) {
    if (!['pair_cache','transport_upgrade_prepared','peer_relay_failed','nat_punch','nat_status','hole_failed','transport_sync','transport_renew','transport_restart','ice_description','ice_candidate','transport_established','transport_failed','turn_request'].includes(message.type)) return false;
    if (member.signal_version !== 2) { fault(ws, "protocol_mismatch", "此消息需要新版协调协议", message); return true; }
    if (messageBytes > 64*1024) { fault(ws, "message_too_large", "ICE message exceeds 64 KiB", message); return true; }
    if (!this.takeRate(ws)) { fault(ws, "rate_limited", "协调消息过于频繁", message); return true; }
    const name = member.device_name;
    if (message.type==='peer_relay_failed') {
      const retained=[...this.records.values()].find(r=>r.online && r.id===message.transport_id && r.upgrade?.active.peer_relay?.device===name &&
        r.upgrade.active.peer_relay.runtime===member.runtime_id && r.upgrade.active.generation===message.transport_generation);
      if(retained) {await handleUpgrade(this,retained,retained.a,{type:'transport_restart',reason:'upgrade_path_lost'});return true;}
      const r=[...this.records.values()].find(r=>r.online && r.id===message.transport_id && r.generation===message.transport_generation && r.peer_relay?.device===name && r.peer_relay.runtime===member.runtime_id);
      if (r) {
        const own=this.member(r.a);
        if (own) await this.handle(own.ws,own.member,{type:'transport_restart',transport_id:r.id,expected_generation:r.generation,
          relay_round:r.round,reason:'peer_relay_failed'});
      }
      return true;
    }
    if (message.type==='hole_failed') {
      const retained=[...this.records.values()].find(r=>r.online && r.id===message.transport_id && r.upgrade?.active.hole?.device===name &&
        r.upgrade.active.hole.relay_runtime===member.runtime_id && r.upgrade.active.generation===message.transport_generation);
      if(retained) {
        if(retained.upgrade.bootstrap && !retained.upgrade.committed) {
          const relay=activeRecord(retained);relay[relayParent]=retained;
          await this.revokeHole(relay);
          relay.hole={device:name,error:'中继路由不可用',generation:relay.generation};
          await this.persist(relay);this.notify(retained,retained.a);this.notify(retained,retained.b);
        } else if(!retained.upgrade.committed) await handleUpgrade(this,retained,retained.a,{type:'transport_restart',reason:'upgrade_path_lost'});
        return true;
      }
      const record=[...this.records.values()].find(r=>r.id===message.transport_id && r.hole?.device===name && r.hole.relay_runtime===member.runtime_id && r.hole.generation===message.transport_generation);
      if (record) {
        await this.revokeHole(record);record.hole={device:name,error:'中继路由不可用',generation:record.generation};
        await this.persist(record);
        this.notify(record,record.a);this.notify(record,record.b);
      } return true;
    }
    if (message.type === "transport_sync" || message.type === "transport_renew") {
      const leases = [];
      for (const r of this.records.values()) if(r.online) grantUpgradeActive(this,r);
      for (const r of this.records.values()) if (r.online && r.hole?.device===name) this.grantHole(r);
      for (const r of this.records.values()) if (r.online && r.peer_relay?.device===name) this.grantPeerRelay(r);
      for (const record of this.records.values()) if ((record.a === name || record.b === name) && record.online) {
        // A lease is a fresh authorization reply, not persistent topology.
        // Reconstructing this value after hibernation requires no storage write.
        if (!record.local_management && record.lease_until<=Date.now() && record.hole && !record.hole.error) {
          record.generation=this.nextGeneration(record);record.ice={};
          record.lease_until=record.local_management?0:Date.now()+LEASE_MS;await this.prepareHole(record);await this.persist(record);
          this.notify(record,record.a);this.notify(record,record.b);
        }
        record.lease_until = record.local_management ? 0 : Date.now() + LEASE_MS;
        this.grantHole(record);
        this.grantPeerRelay(record);
        if (message.type === "transport_sync") this.notify(record, name, true);
        else leases.push({ transport_id: record.id, transport_generation: record.generation, lease_until: String(record.lease_until) });
      }
      if (message.type === "transport_renew") send(ws, { type: "transport_lease", request_id: message.request_id, leases });
      if (message.type === 'transport_sync' && modernMember(member)) {this.resumePending();send(ws,{type:'transport_synced',request_id:message.request_id});}
      return true;
    }
    if (message.type === "turn_request") { await this.turn(ws, member, message); return true; }
    let record = [...this.records.values()].find(r => r.id === message.transport_id && (r.a === name || r.b === name));
    if (!record || !record.online || (record.mappings.length === 0 && record.voice !== true && !record.room_control)) { fault(ws, "transport_not_authorized", "当前设备没有该对端传输关系", message); return true; }
    const generation=message.type==='transport_restart'?message.expected_generation:message.transport_generation;
    if(record.upgrade?.bootstrap && generation===record.upgrade.active.generation) {
      if(record.upgrade.committed && message.type!=='transport_established') return true;
      const parent=record;
      record=activeRecord(parent);record[relayParent]=parent;
    }
    const peerName = record.a === name ? record.b : record.a;
    if (message.type === "transport_failed") {
      if (message.transport_generation === record.generation && ["peer_identity_mismatch", "protocol_mismatch"].includes(message.code)) {
        record.blocked = message.code; await this.persist(record);
        for (const target of [record.a,record.b]) { const peer=this.member(target); if(peer) fault(peer.ws,message.code,"对端身份或协议未通过检查，请核对客户端与协调服务配置",message); }
      }
      return true;
    }
    if (message.type === "transport_restart") {
      if (record.blocked) { fault(ws,record.blocked,"传输校验失败，等待配置或运行实例更新",message); return true; }
      if (!decimal(message.expected_generation)) { fault(ws, "invalid_generation", "传输代次格式无效", message); return true; }
      if (message.expected_generation !== record.generation) { this.notify(record, name, true); return true; }
      if (record.direct_stage === 'pair' && message.reason === 'pair_failed') {
        this.pairs.reject(record);
        record.generation=this.nextGeneration(record); record.direct_stage='ice'; record.phase='direct'; record.round=0;
        record.ice={}; record.established={}; record.retry_after_ms=0; record.direct_failures=0;
        await clearUpgrade(this,record); await this.revokeHole(record); this.revokePeerRelay(record);
        if (!record[relayParent]) await startParallel(this,record);
        await this.persist(record); await this.scheduleCleanup(); this.notify(record,record.a); this.notify(record,record.b); return true;
      }
      if (await handleUpgrade(this,record,name,message)) return true;
      // A successful endpoint can only lose its path explicitly. Delayed
      // discovery failures must not restart an already-established generation.
      if (record.established?.[name]?.generation===record.generation && ['direct','fixed'].includes(record.established[name].path_type) &&
          ['ice_failed','path_failed','direct_exhausted'].includes(message.reason)) {
        this.notify(record,name,true); return true;
      }
      const manual = message.reason==='manual_renomination';
      if (record.profile === FIXED_PROFILE) {
        if (message.phase !== 'fixed') { fault(ws, 'invalid_phase', '固定入口连接只能重试固定路径', message); return true; }
        record.generation = this.nextGeneration(record);
        record.fixed_direction = (record.fixed_direction ?? 0) + 1;
        record.retry = manual ? 1 : (record.retry ?? 0) + 1;
        record.retry_after_ms = manual ? 0 : Math.min(15_000, 1000 * 2 ** Math.min(record.retry - 1, 4));
        record.ice = {}; record.lease_until = record.local_management ? 0 : Date.now() + LEASE_MS;
        await this.persist(record); this.notify(record, record.a); this.notify(record, record.b); return true;
      }
      let wrapped = false;
      const direct = !record.peer_relay && (record.round_mode ? record.round===0 : record.phase==='direct');
      if (record.direct_order===DIRECT_ORDER && direct && record.direct_stage==='punch' && message.reason==='ice_failed') {
        this.notify(record,name,true); return true;
      }
      const startPunch = record.direct_order===DIRECT_ORDER && direct && record.direct_stage!=='punch' && message.reason==='ice_failed';
      const retryDirect = record.punch_version && direct && message.reason==='path_failed' && (record.direct_failures??0)<2;
      if (record.round_mode) {
        const ownOrder = record.relay_orders[record.a === name ? 0 : 1];
        const peerOrder = record.relay_orders[record.a === name ? 1 : 0];
        const allPairs = record.relay_pairing === ALL_PAIRS;
        const maxRound = maxRelayRound(record);
        const requested = manual ? 0 : message.relay_round;
        const expectedPhase = allPairs ? recordPhase(record, requested, record.a === name ? 0 : 1) : relayPhase(requested, ownOrder);
        if (!Number.isSafeInteger(requested) || requested < 0 || requested > maxRound + 1 ||
            (!manual && (allPairs ? (message.phase !== undefined && message.phase !== expectedPhase) : message.phase !== expectedPhase))) { fault(ws, "invalid_phase", "路径轮次或本机阶段无效", message); return true; }
        const current = record.round ?? 0;
        if (requested !== 0 && requested !== current && requested !== current + 1) { fault(ws, "invalid_phase", "路径轮次应按顺序推进", message); return true; }
        const parent=record[relayParent];
        if(parent?.upgrade?.idle && message.reason==='path_failed' && record.relay_plan?.[current-1]?.device &&
            await retryStartupHole(this,parent,record)) {
          await this.persist(parent);this.notify(parent,parent.a);this.notify(parent,parent.b);return true;
        }
        let next = requested > maxRound ? 0 : requested;
        wrapped = next === 0;
        if (record.relay_required) {
          next = usableRelayRound(record, next || 1);
          if (!next) { next = usableRelayRound(record, 1); wrapped = true; }
        }
        if(record[relayParent] && !next) {next=usableRelayRound(record,1);wrapped=true;}
        record.round = next;
      } else {
        const phaseOrder = record.relay_policy === RELAY_POLICY ? orderedPhases : compatiblePhases;
        const phase = manual ? 'direct' : message.phase;
        if (!phaseOrder.includes(phase)) { fault(ws, "invalid_phase", "路径阶段无效", message); return true; }
        const current = phaseOrder.indexOf(record.phase), requested = phaseOrder.indexOf(phase);
        if (requested !== 0 && requested !== current && requested !== current + 1) { fault(ws, "invalid_phase", "路径阶段应按顺序推进", message); return true; }
        wrapped = phase === "direct";
        record.phase = wrapped && record.relay_required ? phaseOrder[1] : phase;
      }
      if (record.punch_version && direct && message.reason==='path_failed') record.direct_failures=(record.direct_failures??0)+1;
      if (startPunch || retryDirect) { record.round=0; record.phase='direct'; wrapped=false; }
      else if (!direct) record.direct_failures=0;
      record.direct_stage = startPunch || (retryDirect && record.direct_stage==='punch') ? 'punch' : 'ice';
      if (startPunch) record.direct_failures=0;
      if (manual) { record.direct_failures=0; record.retry=0; }
      record.manual_probe = manual || (record.manual_probe===true && !wrapped &&
        ['ice_failed','path_failed','direct_exhausted','peer_relay_failed'].includes(message.reason));
      record.generation = this.nextGeneration(record); record.ice = {};record.established={};
      record.pair_resume=null;
      if (!manual && direct && ['path_lost','retry'].includes(message.reason)) this.pairs.start(record);
      record.retry = (record.retry ?? 0) + 1;
      record.relay_only ??= [false,false];
      record.retry_after_ms = record.direct_stage !== 'pair' && wrapped && !manual && message.reason !== "turn_refresh" ? Math.min(15_000, 1000 * 2 ** Math.min(record.retry, 4)) : 0;
      record.lease_until = record.local_management ? 0 : Date.now() + LEASE_MS;
      this.revokePeerRelay(record);
      const tryPeer=direct && !startPunch && !retryDirect && ['ice_failed','path_failed','direct_exhausted'].includes(message.reason);
      if (tryPeer) this.preparePeerRelay(record);
      if (record.hole_version && !record.peer_relay) await this.prepareHole(record);
      if(record.direct_stage!=='pair' && !record[relayParent] && !manual && await startParallel(this,record)) return true;
      await this.persist(record); this.notify(record, record.a); this.notify(record, record.b); return true;
    }
    if (!decimal(message.transport_generation) || message.transport_generation !== record.generation) return true;
    if (message.type==='transport_upgrade_prepared') return handleUpgrade(this,record,name,message);
    if (message.type === "transport_established") {
      if(record.upgrade && (!record.upgrade.committed || message.path_type!==record.upgrade.target)) return true;
      if (record.manual_probe) { record.manual_probe=false; await this.persist(record); }
      if (['direct','fixed','relay','hole','peer_relay'].includes(message.path_type)) {
        record.established??={};
        record.established[name]={generation:record.generation,path_type:message.path_type};
        const cached = this.cache.confirm(record,member,ws,message,punchModel);
        const pairCached = this.pairs.confirm(record,member,ws,message);
        if (pairCached) for (const {node} of this.room.control.nodes.values()) this.pairs.endFromNode(node);
        await this.persist(record);
        if (cached || pairCached) await this.scheduleCleanup();
      }
      record.direct_failures=0;
      if (record.retry || record.retry_after_ms) { record.retry = 0; record.retry_after_ms = 0; await this.persist(record); }
      await finishParallelDirect(this,record);
      await finishUpgrade(this,record);
      await scanPeerUpgrades(this);
      return true;
    }
    if (record.profile === FIXED_PROFILE) { fault(ws, 'invalid_phase', '固定入口连接不接受 ICE 消息', message); return true; }
    if (message.to_peer_id !== peerName) { fault(ws, "transport_not_authorized", "ICE 消息目标不属于该传输", message); return true; }
    // Admit payload and proof together. Rejected messages must not mutate the
    // live arrays and then become permanent duplicates without a replay proof.
    const previous = record.ice[name] ?? { candidates: [], candidate_bytes: 0 };
    const cached = { ...previous, candidates: [...(previous.candidates ?? [])], candidate_bytes: previous.candidate_bytes ?? 0,
      ...(previous.punch ? {punch:[...previous.punch]} : {}) };
    const protectedMessage = ['pair_cache','ice_description','ice_candidate','nat_status'].includes(message.type) || message.type==='nat_punch' && !['start_probe','start_ready'].includes(message.punch?.kind);
    let peerProof;
    if (member.auth_mode==='pake-cpace-v1' && protectedMessage) {
      const p=message.peer_proof;
      if (!p || !validSessionID(p.session) || !decimal(p.sequence, true) ||
          !validBase64(p.body, 32*1024) || !validBase64(p.mac, 32, 32)) {
        fault(ws,'peer_auth_required','协调消息缺少端到端认证',message); return true;
      }
      peerProof={session:p.session,sequence:p.sequence,body:p.body,mac:p.mac};
    }
    let outgoing, changed = true;
    if(message.type==='pair_cache') {
      const value=message.pair, side=record.a===name?0:1;
      if (record.direct_stage!=='pair' || !record.pair_resume || value?.kind!=='ready' ||
          value.revision!==record.pair_resume.revision || value.owner!==record.cache_owners?.[side] ||
          !validBase64(value.nonce,32,32)) return true;
      const pair={kind:'ready',revision:value.revision,owner:value.owner,nonce:value.nonce};
      if (cached.pair_ready && !same(cached.pair_ready,pair)) return true;
      cached.pair_ready=pair; outgoing={type:'pair_cache',pair};
    } else if(message.type==='nat_punch') {
      const index=record.a===name?0:1, p=message.punch;
      const starting=['start_probe','start_ready'].includes(p?.kind);
      if (starting && record.punch_start!==PUNCH_START || p?.kind==='go' && record.punch_start===PUNCH_START) return true;
      const direct=record.round_mode?record.round===0:record.phase==='direct';
      if(!record.punch_version || !direct || record.relay_required || (!record.local_management && record.lease_until<=Date.now()) || record.runtime[index]!==member.runtime_id || record.epochs[index]!==member.transport_epoch) return true;
      const rejectCalibration=reason=>{
        if(p?.kind==='calibrated') send(ws,{type:'error',code:'punch_calibration_rejected',
          message:`第 ${p.round} 轮校准 ${p.trial} 结果未转发：${reason}`,request_id:message.request_id,
          transport_id:record.id,transport_generation:record.generation,punch:{kind:p.kind,round:p.round,trial:p.trial}});
        return true;
      };
      if(!validPunch(p)) return rejectCalibration('结果格式或端口计划无效');
      if(record.direct_order===DIRECT_ORDER && record.direct_stage!=='punch') return true;
      cached.punch??=[];
      const previous=cached.punch.find(v=>v.kind===p.kind && v.round===p.round && (!['calibrate','calibrated','start_probe','start_ready'].includes(p.kind) || v.trial===p.trial));
      if(previous) return true;
      if(cached.punch.length>=(record.punch_start?112:record.punch_cone_pool?80:record.punch_calibration?40:record.punch_schedule?20:12)) return rejectCalibration('本代次协调消息达到上限');
      const other=record.ice[peerName]?.punch??[];
      const both=[cached.punch,other];
      const cacheEnabled=this.cache.enabled(record);
      if (p.snapshot?.cache_until!==undefined && (!cacheEnabled || p.kind!=='offer' ||
          p.snapshot.cache_until>Date.parse(p.snapshot.probed_at)+this.cache.ttl*1000)) return true;
      const modelReuse=record.punch_calibration===PUNCH_CALIBRATION && record.punch_schedule===PUNCH_SCHEDULE && reusePunchModels(both);
      const refreshModels=modelReuse && both.some(list=>list.some(v=>v.kind==='failed' && v.round===p.round-1 && v.result==='refresh'));
      const refreshAtStart=cacheEnabled && p.round===1 && both.some(list=>list.some(v=>v.kind==='offer' && v.snapshot.cache_until));
      if (p.kind==='failed' && p.result==='refresh' && !modelReuse) return true;
      if (modelReuse && (starting || ['model','calibrate','calibrated','ready','go'].includes(p.kind))) {
        if (p.round>1 && !both.every(list=>list.some(v=>v.kind==='failed' && v.round===p.round-1))) return rejectCalibration('双方上一轮尚未结束');
        if (p.kind==='model' && !refreshModels && !refreshAtStart) return true;
      }
      let pool;
      if (p.round>3) {
        if (record.punch_cone_pool!==PUNCH_CONE_POOL || !starting && !['pool_select','calibrate','calibrated','go','failed'].includes(p.kind)) return true;
        pool=conePoolState(both,p.round,cacheEnabled);
        if (!pool || p.mode!==undefined && p.mode!==pool.mode) return rejectCalibration('换 IP 条件或双方模式不一致');
        if (p.kind==='pool_select') {
          if (pool.cone!==0 || p.plan.ip===pool.original.ip || !pool.model.ip_evidence.some(e=>e.ip===p.plan.ip) ||
              !samePunchPlan(p.plan,{...pool.original,ip:p.plan.ip}) || both[0].some(v=>v.kind==='pool_select' && v.plan.ip===p.plan.ip)) return true;
        } else if (!pool.selection) return rejectCalibration('锥形端尚未选择备用 IP');
        if (p.kind==='calibrated' && p.result==='ok' && pool.cone===0 && !samePunchPlan(p.plan,pool.selection.plan)) return rejectCalibration('锥形端未沿用保留的端口计划');
      }
      if (p.kind==='pool_select' && !pool) return true;
      if(['ready','calibrated'].includes(p.kind) && p.mode==='pool' && (!cached.punch.some(v=>v.kind==='offer' && v.pool_prediction===true) || !other.some(v=>v.kind==='offer' && v.pool_prediction===true))) return rejectCalibration('双方未声明地址池扫描能力');
      if(['reserve','reserved','model'].includes(p.kind) && record.punch_schedule!==PUNCH_SCHEDULE) return true;
      if(p.kind==='reserve' && name!==record.a) return true;
      if(p.kind==='reserved' && (name!==record.b || !other.some(v=>v.kind==='reserve'))) return true;
      if(record.punch_schedule && (starting || ['model','calibrate','calibrated','ready','go'].includes(p.kind))) {
        const first=name===record.a?cached.punch:other, second=name===record.b?cached.punch:other;
        if(!first.some(v=>v.kind==='reserve') || !second.some(v=>v.kind==='reserved')) return rejectCalibration('双方打洞时段预约尚未完成');
      }
      if (['calibrate','calibrated'].includes(p.kind) || p.trial!==undefined) {
        if (record.punch_calibration!==PUNCH_CALIBRATION) return rejectCalibration('双方未协商同步校准能力');
      }
      if (record.punch_calibration && (starting || ['calibrate','calibrated','ready','go'].includes(p.kind))) {
        if (p.kind==='ready') return true; // Successful calibrated messages carry the plans.
        if (!integer(p.trial,1,3)) return true;
        const at=(list,kind,trial=p.trial)=>list.find(v=>v.kind===kind && v.round===p.round && (kind==='model' || v.trial===trial));
        if (both.some(list=>list.some(v=>v.kind==='abort' || v.kind==='failed' && v.round===p.round))) return true; // Late results after a round ended are harmless.
        if (p.kind==='calibrate') {
          const modelsReady=modelReuse && !refreshModels ? both.every(list=>punchModel(list,p.round)) : both.every(list=>at(list,'model'));
          if (!pool && !modelsReady || both.some(list=>list.some(v=>v.kind==='go' && v.round===p.round))) return true;
          if (p.trial>1) {
            const results=both.map(list=>at(list,'calibrated',p.trial-1)?.result);
            if (!results.every(v=>v==='ok' || v==='retry') || !results.includes('retry')) return true;
          }
        } else if (p.kind==='calibrated') {
          if (!both.every(list=>at(list,'calibrate'))) return rejectCalibration('未收到双方同轮同序号的准备确认');
        } else {
          if (!both.every(list=>at(list,'calibrated')?.result==='ok')) return true;
          if (both.some(list=>list.some(v=>v.round===p.round && v.trial>p.trial))) return true;
          if (starting && both.some(list=>at(list,'go'))) return true;
        }
      }
      if(p.kind==='go' && (name!==record.a || !record.punch_calibration && (!cached.punch.some(v=>v.kind==='ready' && v.round===p.round) || !other.some(v=>v.kind==='ready' && v.round===p.round)))) return true;
      if(p.kind==='ice_start' && name!==record.a) return true;
      if (starting) {
        const generation=record.generation,iceState=record.ice;
        const current=()=>record.generation===generation && record.ice===iceState &&
          ![record.a,record.b].some(n=>record.ice[n]?.punch?.some(v=>v.kind==='abort' || v.kind==='failed' && v.round===p.round));
        const probe=cached.punch.find(v=>v.kind==='start_probe' && v.round===p.round && v.trial===p.trial);
        if(p.kind==='start_ready' && (!probe || probe.nonce!==p.nonce || Date.now()-cached.start_probe_at>15000 || Date.now()<cached.start_probe_at)) return true;
        const value={kind:p.kind,round:p.round,trial:p.trial,nonce:p.nonce};
        if(p.kind==='start_ready') value.rtt_ms=p.rtt_ms;
        else cached.start_probe_at=Date.now();
        cached.punch.push(value);
        record.ice[name]=cached;
        if(p.kind==='start_probe') {
          await this.persist(record);
          if(!current()) return true;
          send(ws,{type:'nat_punch',transport_id:record.id,transport_generation:record.generation,peer_device:peerName,
            punch:{kind:'start_echo',round:p.round,trial:p.trial,nonce:p.nonce}});
          return true;
        }
        const names=[record.a,record.b];
        const ready=names.map(n=>record.ice[n]?.punch?.find(v=>v.kind==='start_ready' && v.round===p.round && v.trial===p.trial));
        const endpoints=names.map(n=>this.member(n));
        const complete=ready.every(Boolean) && endpoints.every(Boolean) && names.every(n=>{
          const age=Date.now()-record.ice[n].start_probe_at;
          return age>=0 && age<=15000;
        });
        if(complete) record.ice[record.a].punch.push({kind:'go',round:p.round,trial:p.trial});
        await this.persist(record);
        if(complete && current()) {
          const maxRTT=Math.max(...ready.map(v=>v.rtt_ms));
          // Persist once, then enqueue both commands without intervening awaits.
          for(let i=0;i<2;i++) send(endpoints[i].ws,{type:'nat_punch',transport_id:record.id,transport_generation:record.generation,peer_device:names[1-i],
            punch:{kind:'go',round:p.round,trial:p.trial,nonce:ready[i].nonce,delay_ms:Math.ceil((maxRTT-ready[i].rtt_ms)/2)}});
        }
        return true;
      }
      cached.punch.push(p); outgoing={type:'nat_punch',punch:p};
    } else if(message.type==='nat_status') {
      const index=record.a===name?0:1;
      if(record.relay_required || (!record.local_management && record.lease_until<=Date.now()) || record.runtime[index]!==member.runtime_id || record.epochs[index]!==member.transport_epoch || !validNATPlan(message.nat) || (cached.nat_status_at && Date.now()-cached.nat_status_at<30_000))return true;
      cached.nat_status=message.nat;cached.nat_status_at=Date.now();outgoing={type:'nat_status',nat:message.nat};
    } else if (message.type === "ice_description") {
      if (typeof message.ufrag !== "string" || !/^[A-Za-z0-9+/_=-]{4,256}$/.test(message.ufrag) || typeof message.pwd !== "string" || message.pwd.length < 22 || message.pwd.length > 256) { fault(ws,"invalid_ice_description","ICE 描述格式无效",message); return true; }
      const description = { ufrag: message.ufrag, pwd: message.pwd };
      if (cached.description && !same(cached.description, description)) { fault(ws,"invalid_ice_description","同一代次的 ICE 凭据已固定",message); return true; }
      changed = !cached.description;
      cached.description = description; outgoing = { type: message.type, ...description };
    } else if (message.end_of_candidates === true) { changed = !cached.end; cached.end = true; outgoing = { type: message.type, end_of_candidates: true }; }
    else {
      const candidate = message.candidate;
      if (typeof candidate !== "string" || candidate.length > 2048 || candidate.length < 10 || /[\r\n]/.test(candidate)) { fault(ws,"invalid_ice_candidate","ICE 候选格式无效",message); return true; }
      if (record.relay_only?.[record.a === name ? 0 : 1] && !/\styp relay(?:\s|$)/.test(candidate)) { fault(ws,"invalid_ice_candidate","仅中继设备不能发布直连候选",message); return true; }
      if (cached.candidates.includes(candidate)) return true;
      if (cached.end || cached.candidates.length >= MAX_CANDIDATES || cached.candidate_bytes + candidate.length > 16*1024) { fault(ws,"candidate_limit","ICE 候选达到本代次上限",message); return true; }
      cached.candidates.push(candidate); cached.candidate_bytes += candidate.length; outgoing = { type: message.type, candidate };
    }
    if (member.auth_mode==='pake-cpace-v1' && protectedMessage) {
      const proofs={...cached.proofs,[proofKey(message)]:peerProof};
      if (JSON.stringify(proofs).length>512*1024) { fault(ws,'candidate_limit','认证消息缓存达到上限',message);return true; }
      cached.proofs=proofs;
      outgoing.peer_proof=peerProof;
      changed=true;
    }
    record.ice[name] = cached;
    // Candidates, credentials and NAT diagnostics do not change the panel.
    // Repeated descriptions/end markers still replay to the peer without a write.
    if (changed) await this.persist(record, message.type === 'nat_punch');
    const peer = this.member(peerName); if (peer) send(peer.ws, { ...outgoing, transport_id: record.id, transport_generation: record.generation, peer_device: name });
    return true;
  }
  async turn(ws, member, message) {
    if (!/^[A-Za-z0-9-]{1,64}$/.test(message.request_id ?? "")) { fault(ws,"invalid_request","中继请求缺少标识",message); return; }
    if (![...this.records.values()].some(r => r.online && r.profile !== FIXED_PROFILE && (r.a === member.device_name || r.b === member.device_name))) { fault(ws,"transport_not_authorized","先建立有效的非固定入口设备关系再请求中继",message); return; }
    if (!this.env.TURN_BROKER) { fault(ws,"relay_unavailable","中继服务未配置，直连仍可使用",message); return; }
    const runtime = member.runtime_id;
    try {
      const broker = this.env.TURN_BROKER.get(this.env.TURN_BROKER.idFromName("global"));
      const response = await broker.fetch(new Request("https://turn-broker/credentials", { method:"POST", body:JSON.stringify({room:this.state.id.toString(),device:member.device_name,ttl:message.ttl}) }));
      const result = await response.json();
      const current = this.member(member.device_name);
      if (!current || current.ws !== ws || current.member.runtime_id !== runtime) return;
      if (!response.ok) { fault(ws,result.code ?? "relay_unavailable","中继服务暂不可用，直连仍在尝试",message); return; }
      send(ws,{type:"turn_servers",request_id:message.request_id,ice_servers:result.ice_servers,expire_at:String(result.expire_at),refresh_at:String(result.refresh_at)});
    } catch { fault(ws,"relay_unavailable","中继服务暂不可用，直连仍在尝试",message); }
  }
}

function turnURLPriority(url) {
  if (typeof url !== "string" || url.length > 512) return Infinity;
  const match = /^(turns?):(?:[A-Za-z0-9._-]+|\[[0-9A-Fa-f:]+\]):(\d+)(?:\?transport=(udp|tcp))?$/.exec(url);
  if (!match) return Infinity;
  const [, scheme, port, queryProtocol] = match;
  const protocol = queryProtocol ?? (scheme === "turns" ? "tcp" : "udp");
  if (scheme === "turn" && protocol === "udp" && port === "3478") return 0;
  if (scheme === "turns" && protocol === "tcp") return port === "5349" ? 3 : port === "443" ? 4 : Infinity;
  if (scheme === "turn" && protocol === "tcp") return port === "3478" ? 1 : port === "80" ? 2 : Infinity;
  return Infinity;
}

export function validateTurnResponse(data) {
  const raw = data?.iceServers ?? data?.ice_servers;
  const list = Array.isArray(raw) ? raw : raw && typeof raw === "object" ? [raw] : null;
  if (!Array.isArray(list) || list.length > 8) throw new Error("invalid TURN response");
  const result = [];
  for (const server of list) {
    const urls = typeof server.urls === "string" ? [server.urls] : server.urls;
    if (!Array.isArray(urls) || urls.length > 8) throw new Error("invalid TURN URLs");
    const accepted = [...new Set(urls.filter(url => Number.isFinite(turnURLPriority(url))))].sort((a,b) => turnURLPriority(a)-turnURLPriority(b));
    if (!accepted.length) continue;
    if (typeof server.username !== "string" || !server.username || server.username.length > 512 || typeof server.credential !== "string" || !server.credential || server.credential.length > 1024) throw new Error("invalid TURN credentials");
    result.push({urls:accepted,username:server.username,credential:server.credential});
  }
  if (!result.length) throw new Error("no supported TURN endpoints");
  return result;
}

const TURN_MIN_VALIDITY_MS = 60_000;
const TURN_REFRESH_RETRY_MS = 60_000;
class TurnRefreshUnavailable extends Error {}

export class TurnBroker {
  constructor(state, env) { this.state = state; this.env = env; this.inflight = new Map(); this.issuing = 0; }
  async scheduleAt(at) {
    const current = await this.state.storage.getAlarm?.();
    if (current == null || current > at) await this.state.storage.setAlarm(at);
  }
  async fetch(request) {
    if (request.method !== "POST" || new URL(request.url).pathname !== "/credentials") return Response.json({code:"not_found"},{status:404});
    if (!this.env.TURN_KEY_ID || !this.env.TURN_KEY_API_TOKEN) return Response.json({code:"relay_unavailable"},{status:503});
    let input;
    try { const body=await request.text(); if(body.length>4096)throw new Error(); input=JSON.parse(body); } catch {return Response.json({code:"invalid_request"},{status:400});}
    if (!validRoomName(input.room)||!validDeviceName(input.device)) return Response.json({code:"invalid_request"},{status:400});
    const ttl=Math.max(600,Math.min(21600,Number.isFinite(input.ttl)?Math.floor(input.ttl):21600));
    const identityKey=JSON.stringify([input.room,input.device,this.env.TURN_KEY_ID,this.env.TURN_POLICY_VERSION??"1"]);
    // Invalidate filtered endpoint caches from before plain TURN/TCP support,
    // while retaining the existing per-device issuance rate-limit identity.
    const key=JSON.stringify([identityKey,ttl,RELAY_POLICY,"standard-ports-first"]);
    let job=this.inflight.get(key);
    if (!job) {
      job=this.issue(key,ttl,identityKey,input.room);this.inflight.set(key,job);
    }
    try{return Response.json(await job);}catch(error){return Response.json({code:error?.message==="rate_limited"?"turn_rate_limited":"relay_unavailable"},{status:error?.message==="rate_limited"?429:503});}
    finally{if(this.inflight.get(key)===job)this.inflight.delete(key);}
  }
  async issue(key,ttl,identityKey,room) {
    const keyID=this.env.TURN_KEY_ID, policy=this.env.TURN_POLICY_VERSION??"1", apiToken=this.env.TURN_KEY_API_TOKEN;
    const sameKey=()=>this.env.TURN_KEY_ID===keyID && (this.env.TURN_POLICY_VERSION??"1")===policy && this.env.TURN_KEY_API_TOKEN===apiToken;
    const digest=async text=>[...new Uint8Array(await crypto.subtle.digest("SHA-256",new TextEncoder().encode(text)))].map(n=>n.toString(16).padStart(2,"0")).join("");
    const storageKey=`turn_cache:${await digest(key)}`, now=Date.now();
    const cached=await this.state.storage.get(storageKey);
    if(cached?.expire_at>now+TURN_MIN_VALIDITY_MS && (cached.refresh_retry_at>now || cached.refresh_at>now+30_000))return cached;
    const fallback=async error=>{
      const retryNow=Date.now();
      if (!(error instanceof TurnRefreshUnavailable || error?.message==='rate_limited') || !sameKey() || !(cached?.expire_at>retryNow+TURN_MIN_VALIDITY_MS)) throw error;
      const retryAt=Math.min(retryNow+TURN_REFRESH_RETRY_MS,cached.expire_at-TURN_MIN_VALIDITY_MS);
      // Preserve the actual expiry. Both the broker and clients defer retries,
      // including when the broker is reconstructed during this interval.
      const retained={...cached,refresh_at:retryAt,refresh_retry_at:retryAt};
      await this.state.storage.put(storageKey,retained);
      await this.scheduleAt(retained.expire_at);
      return retained;
    };
    // Cached replies and coalesced callers do not consume issuance slots.
    if(this.issuing>=8)return fallback(new Error("rate_limited"));
    this.issuing++;
    try {
      const [deviceHash,roomHash]=await Promise.all([digest(identityKey),digest(room)]);
      await this.state.storage.transaction(async tx=>{
        const take=async(k,window,limit)=>{let r=await tx.get(k);const w=Math.floor(now/window);if(!r||r.window!==w)r={window:w,count:0};if(r.count>=limit)throw new Error("rate_limited");r.count++;r.expire_at=now+window*2;await tx.put(k,r);};
        await take("turn_rate:global",60_000,60);await take(`turn_rate:room:${roomHash}`,60_000,30);await take(`turn_rate:device:${deviceHash}`,300_000,3);
      });
      // Global/room rate rows expire first. The alarm subsequently schedules the
      // next actual expiry instead of scanning a six-hour cache every five minutes.
      await this.scheduleAt(now+120_000);
      const response=await fetch(`https://rtc.live.cloudflare.com/v1/turn/keys/${encodeURIComponent(keyID)}/credentials/generate-ice-servers`,{
        method:"POST",headers:{Authorization:`Bearer ${apiToken}`,"Content-Type":"application/json"},body:JSON.stringify({ttl}),signal:AbortSignal.timeout(6000),
      }).catch(()=>{throw new TurnRefreshUnavailable('TURN API unreachable');});
      if(response.status===429 || response.status>=500)throw new TurnRefreshUnavailable('TURN API temporarily unavailable');
      if(!response.ok)throw new Error("TURN API failed");
      const data=await response.text().catch(()=>{throw new TurnRefreshUnavailable('TURN API response interrupted');});if(data.length>64*1024)throw new Error("TURN API response limit");
      const ice_servers=validateTurnResponse(JSON.parse(data));
      if(!sameKey())throw new Error("key changed");
      const result={ice_servers,expire_at:now+ttl*1000,refresh_at:now+Math.floor(ttl*1000*0.8)};
      await this.state.storage.put(storageKey,result);
      await this.scheduleAt(result.expire_at);
      return result;
    } catch(error) { return await fallback(error); }
    finally { this.issuing--; }
  }
  async alarm(){
    const entries=await this.state.storage.list({prefix:"turn_cache:"});const now=Date.now();
    const rates=await this.state.storage.list({prefix:"turn_rate:"});
    let next=null;
    for(const [key,value] of [...entries,...rates]) {
      if(!Number.isFinite(value.expire_at)||value.expire_at<=now)await this.state.storage.delete(key);
      else next=next===null?value.expire_at:Math.min(next,value.expire_at);
    }
    if(next!==null)await this.state.storage.setAlarm(next);
    else await this.state.storage.deleteAlarm?.();
  }
}
