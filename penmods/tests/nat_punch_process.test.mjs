import { readFileSync } from 'node:fs';
import vm from 'node:vm';
import test from 'node:test';
import assert from 'node:assert/strict';

test('Pair cache details show readiness, packet counts and the actual socket target', () => {
    const context = vm.createContext({ WorkerScript: { sendMessage() {} } });
    vm.runInContext(readFileSync(new URL('../components/NATPunchProcessWorker.js', import.meta.url), 'utf8'), context);
    const socket = { id: '7/1', role: 'business', round: 1, trial: 0, state: 'bound',
        bound_address: '192.168.1.2:33000', local_address: '192.168.1.2:33000', created_ms: '1', probes_sent: 0, acks_received: 0 };
    const round = { round: 1, trial: 0, stage: 'pair_ready', targets: ['203.0.113.2:34000'] };
    const run = { generation: '7', phase: 'pair', state: 'running', stage: 'pair_cache', elapsed_ms: '20',
        started_at: '2026-12-20T00:00:00Z', rounds: [], sockets: [] };
    context.options = { generation: '7', round: 1, trial: -1, tab: 'ports' };
    const update = (sequence, events = []) => context.merge({ selected_generation: '7', attempts: [run],
        nat_punch_process: { attempts: [run], sequence, events } });
    update('0');
    let frame = context.projection();
    assert.equal(frame.attempts[0].label, '配对缓存重连 · 7');
    assert.equal(frame.hero.subtitle, '配对缓存重连');
    assert.equal(frame.hero.title, '恢复配对缓存');
    run.stage = 'pair_ready';
    run.rounds = [round];
    run.sockets = [socket];
    update('1', [{ sequence: '1', kind: 'stage', stage: 'pair_ready', round: 1, trial: 0, round_snapshot: round }]);
    frame = context.projection();
    assert.equal(frame.hero.title, '等待对端就绪');
    assert.deepEqual(JSON.parse(JSON.stringify(frame.metrics)).map(metric => metric.text), ['0', '0', '1', '1']);
    assert.equal(frame.matrix.socketCount, 1);
    assert.equal(frame.matrix.targetCount, 1);
    run.stage = round.stage = 'udp';
    socket.state = 'probing';
    socket.probes_sent = 2;
    socket.acks_received = 1;
    update('3', [
        { sequence: '2', kind: 'probe_sent', direction: 'out', packet: 'PROBE', round: 1, trial: 0,
            socket_id: socket.id, local_address: socket.local_address, remote_address: round.targets[0], elapsed_ms: '10' },
        { sequence: '3', kind: 'ack_received', direction: 'in', packet: 'ACK', round: 1, trial: 0,
            socket_id: socket.id, local_address: socket.local_address, remote_address: round.targets[0], elapsed_ms: '20' },
    ]);
    frame = context.projection();
    assert.equal(frame.hero.title, 'UDP 端口探测');
    assert.deepEqual(JSON.parse(JSON.stringify(frame.metrics)).map(metric => metric.text), ['2', '1', '1', '1']);
    assert.equal(frame.matrix.cells[0][0].label, '已回应');
});

test('Discovery keeps earlier sampling when the next refresh is read incrementally', () => {
    const context = vm.createContext({ WorkerScript: { sendMessage() {} } });
    vm.runInContext(readFileSync(new URL('../components/NATPunchProcessWorker.js', import.meta.url), 'utf8'), context);
    const reply = (generation, startedAt, sequence, events) => ({
        selected_generation: '7', stream: 'discovery', has_discovery: true,
        nat_punch_process: { sequence, attempts: [{ generation, started_at: startedAt }], events },
    });
    context.merge(reply('1', '2026-12-18T00:00:00Z', '2', [{ sequence: '1', kind: 'stage' }, { sequence: '2', kind: 'mapped' }]));
    const result = context.merge(reply('3', '2026-12-18T00:00:10Z', '4', [{ sequence: '3', kind: 'stage' }, { sequence: '4', kind: 'mapped' }]));
    assert.equal(result.reset, false);
    assert.deepEqual(JSON.parse(JSON.stringify(context.records['7/discovery'].events)).map(event => event.sequence), ['1', '2', '3', '4']);
    assert.equal(context.merge(reply('3', '2026-12-18T00:01:00Z', '1', [{ sequence: '1', kind: 'stage' }])).reset, true);
    assert.equal(context.records['7/discovery'].events.length, 1);
});
