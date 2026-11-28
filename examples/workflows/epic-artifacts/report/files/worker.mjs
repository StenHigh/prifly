import { createHash } from 'node:crypto';
import { existsSync, readFileSync, writeFileSync } from 'node:fs';
import { setTimeout } from 'node:timers/promises';

const envelope = JSON.parse(readFileSync(0, 'utf8'));
const context = JSON.parse(readFileSync(process.env.PRIFLY_CONTEXT_FILE, 'utf8'));
const data = name => JSON.parse(readFileSync(context.inputs[name].path, 'utf8'));
const task = data('task');
// The example driver releases this gate only after observing the second Run wait.
if (task.gate) {
  const limit = Date.now() + 25000;
  while (!existsSync(task.gate)) {
    if (Date.now() > limit) throw new Error('The example driver did not release its gate');
    await setTimeout(25);
  }
}
const sources = ['left', 'right'].filter(name => context.inputs[name]).map(name => data(name).name);
const result = Buffer.from(JSON.stringify({name: task.name, sources}));
const slot = context.outputs.report;
writeFileSync(slot.path, result);
writeFileSync(3, JSON.stringify({
  schema_version: '1',
  run_id: envelope.run_id,
  attempt_id: envelope.attempt_id,
  step_instance_id: envelope.step_instance_id,
  envelope_digest: process.env.PRIFLY_ENVELOPE_DIGEST,
  verdict: 'pass',
  summary: 'Report written',
  outputs: {report: {
    artifact_id: slot.artifact_id,
    revision: slot.revision,
    digest: 'sha256:' + createHash('sha256').update(result).digest('hex'),
  }},
  evidence_refs: [],
  effect_receipt_refs: [],
}) + '\n');
