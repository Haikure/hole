import { readFileSync } from 'node:fs';
import vm from 'node:vm';
import test from 'node:test';
import assert from 'node:assert/strict';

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
