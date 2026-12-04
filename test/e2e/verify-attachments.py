"""Run inside fixture_environment.py, with an absolute path to the built CLI."""
import base64
import hashlib
import json
import os
import shutil
import subprocess
import sys
from pathlib import Path

binary = Path(sys.argv[1]).resolve(strict=True)
source = Path(__file__).resolve().parents[2]
project = Path.cwd() / "project"
authority = Path.cwd() / "authority"
project.mkdir()
def cli(*args, executable=binary):
    result = subprocess.run([executable, "--json", *args], cwd=project, capture_output=True, text=True, timeout=240)
    if result.returncode:
        raise RuntimeError(f"{args}: {result.stderr}")
    return json.loads(result.stdout)

prestable = os.environ.get("PRIFLY_PRESTABLE_BINARY")
cli("project", "init", "--repository", project, "--state-root", authority, executable=prestable or binary)
if prestable:
    cli("project", "local", "set", "--executable", binary)
pkg = project / ".prifly/workflows/csv"
shutil.copytree(source / "examples/workflows/csv-report", pkg)
workflow = pkg/"workflow.yaml"
workflow.write_text(workflow.read_text().replace("timeout_ms: 10000","timeout_ms: 120000"))
(project / ".prifly/project.yaml").write_text("""schema_version: prifly-project-profile/3
hosts: {codex-cli: .codex/skills}
packages:
  csv: {source: .prifly/workflows/csv}
launches:
  csv:
    title: Attachment acceptance
    description: Check captured links and explicit input and output attachments.
    kind: workflow
    workflow: .prifly/workflows/csv/workflow.yaml
""")
node = subprocess.check_output(["node", "-p", "process.execPath"], text=True).strip()
cli("project", "local", "set", "--allow-executable", "node=" + node)
worker = pkg / "files/worker.mjs"
text = worker.read_text().replace("const lines = read('csv').replace", "const lines = read('csv').split('#')[0].replace")
insert = """
      const html='<h1>Review</h1>';
      writeFileSync('review.html',html);
      const common={schema_version:'artifact-attachments/1',run_id:envelope.run_id,step_instance_id:envelope.step_instance_id,
        attempt_id:envelope.attempt_id,envelope_digest:result.envelope_digest};
      function attach(name, target) {
        writeFileSync('attach.json',JSON.stringify({...common,command_id:'command:'+name,...target}));
        return JSON.parse(execFileSync(BINARY,['--json','step','attach','--file','attach.json'],{encoding:'utf8'}));
      }
      const input={parent:envelope.input_artifacts.rows,path:'review.html'};
      const receipt=attach('input',input);
      unlinkSync('review.html');
      attach('input',input);
      attach('nested',{parent:receipt.ref,url:'https://example.org/review'});
      attach('output',{output_port:'report',url:'https://example.org/output'});
      if (read('rows').includes('RejectFixture')) throw new Error('Fixture rejection after attach');
      writeFileSync('proof.md','test result');
      writeFileSync('design.md','# Frozen design'+String.fromCharCode(10));
      writeFileSync('trace.bin',Buffer.from([0,255,1]));
      attach('trace',{parent:envelope.input_artifacts.rows,path:'trace.bin'});
""".replace("BINARY", json.dumps(str(binary)))
text = "import {execFileSync} from 'node:child_process';\nimport {unlinkSync} from 'node:fs';\n" + text
planning = """
      writeFileSync('planning.html','<h1>Review</h1>');
      writeFileSync('planning-attach.json',JSON.stringify({
        schema_version:'artifact-attachments/1',command_id:'command:planning',run_id:envelope.run_id,
        step_instance_id:envelope.step_instance_id,attempt_id:envelope.attempt_id,envelope_digest:result.envelope_digest,
        output_port:'rows',path:'planning.html'
      }));
      execFileSync(BINARY,['--json','step','attach','--file','planning-attach.json']);
""".replace("BINARY", json.dumps(str(binary)))
text = text.replace("case 'validate': {", "case 'validate': {" + planning)
text = text.replace("case 'report': {", "case 'report': {" + insert).replace("Pri-Fly CSV report\\nRows:", "See proof.md and design.md\\nRows:")
worker.write_text(text)
documents = project / "documents"
documents.mkdir()
(project / "design.md").write_bytes(b"Wrong source directory")
(documents / "screen.png").write_bytes(base64.b64decode("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+/l9sAAAAASUVORK5CYII="))
video_ref = ""
if len(sys.argv) == 4:
    subprocess.run(["node", source/"test/e2e/attachments-browser.cjs", *sys.argv[2:],
                    "record", documents/"session.webm"], check=True, timeout=60)
    video_ref = " session.webm"
(documents / "rows.csv").write_text("name,amount\nFirst,1\n# [design](design.md) https://example.org/spec missing.md screen.png" + video_ref)
original = b"# Frozen design\n"
(documents / "design.md").write_bytes(original)
def read(*args):
    return cli("--project", authority, *args)

if prestable:
    old_id = cli("project", "start", "--launch", "csv", "--input", "csv=documents/rows.csv",
                 "--allow-execution", executable=prestable)["run_id"]
    old_run = read("run", "status", old_id)["run"]
    assert old_run["outcome"] == "succeeded", old_run["diagnostics"]
    old_index = read("artifact", "attachments", "--run", old_id)
    shared = next(row["ref"] for row in old_index["attach"] if row.get("target") == "design.md")
    preview = read("storage", "runs", "preview")
    assert preview["generation"] == 0 and list(preview["runs"]) == [old_id], preview
    apply_args = ("storage", "runs", "retire", "--expected-review-digest", preview["review_digest"])
    result = read(*apply_args)
    assert result["deleted_runs"] == 1 and read(*apply_args) == result
    ref_file = project / "retained-attachment.json"
    ref_file.write_text(json.dumps(shared))
    retained_file = project / "retained-attachment.md"
    read("artifact", "export", "--ref", ref_file, "--output", retained_file)
    assert retained_file.read_bytes() == original
    for executable, expected in [(binary, "run_retired"), (prestable, "unsupported_storage_version")]:
        refused = subprocess.run([executable, "--json", "--project", authority, "run", "status", old_id],
                                 capture_output=True, text=True, timeout=30)
        assert refused.returncode and json.loads(refused.stderr)["code"] == expected, refused.stderr
    print(json.dumps({"retired": old_id, "review": preview["review_digest"], "legacy_client": "refused"}))

start = cli("project","start","--launch","csv","--input","csv=documents/rows.csv","--allow-execution")
run_id = start["run_id"]
run = read("run","status",run_id)["run"]
assert run["outcome"] == "succeeded", (run_id,run["status"],run["diagnostics"])
(documents / "design.md").unlink()
index = read("artifact","attachments","--run",run_id)
rows = index["attach"]
by_target = {r["target"]:r for r in rows}
design_rows = [row for row in rows if row["target"] == "design.md"]
assert len(design_rows) == 2
if prestable:
    assert design_rows[0]["ref"]["digest"] == shared["digest"]
    after = read("storage", "runs", "preview")
    assert after["generation"] == 1 and not after["runs"] and not after["protected"], after
    assert cli("project", "queue", "list")["tasks"] == []
assert design_rows[0]["ref"] == design_rows[1]["ref"]
assert run["input_artifacts"]["csv"] in [row["parent"] for row in design_rows]
assert run["output_artifacts"]["report"] in [row["parent"] for row in design_rows]
assert by_target["missing.md"]["reason"] == "file_missing"
assert by_target["proof.md"]["parent"] == run["output_artifacts"]["report"]
assert by_target["https://example.org/output"]["parent"] == run["output_artifacts"]["report"]
assert by_target["https://example.org/review"]["parent"] == by_target["review.html"]["ref"]
assert by_target["planning.html"]["ref"] == by_target["review.html"]["ref"]
assert sum(r.get("target")=="review.html" for r in rows)==1
for name, expected in [("design.md",original),("review.html",b"<h1>Review</h1>"),("proof.md",b"test result"),("trace.bin",bytes([0,255,1]))]:
    ref = by_target[name]["ref"]
    (project / "ref.json").write_text(json.dumps(ref))
    exported = project / (name+".export")
    read("artifact","export","--ref",project/"ref.json","--output",exported)
    assert exported.read_bytes()==expected and ref["digest"]=="sha256:"+hashlib.sha256(expected).hexdigest()
print(json.dumps({"run_id":run_id,"outcome":run["outcome"],"attempts":len(run["attempts"]),"verified_targets":sorted(by_target)},ensure_ascii=False))

# Exercise the session host transport separately, through a real assisted call.
review = project / ".prifly/workflows/review"
shutil.copytree(source/"examples/compile-parameters/package",review)
profile = project / ".prifly/project.yaml"
profile.write_text(profile.read_text().replace("packages:\n","packages:\n  review: {source: .prifly/workflows/review}\n").replace("launches:\n","launches:\n  review: {title: Review, description: Collect evidence, kind: workflow, workflow: .prifly/workflows/review/workflow.yaml}\n"))
(project/"task.json").write_text(json.dumps({"description":"Review design.md"}))
(project/"design.md").write_text("Revised design")
started = cli("project","start","--launch","review","--host","codex-cli","--input","task=task.json")
assisted_id = started["run_id"]
task = read("session","task","--run",assisted_id)
input_ref = task["context"]["inputs"]["task"]["ref"]
workspace = Path(task["workspace"])
(workspace/"review.html").write_text("<h1>Assisted review</h1>")
command = {key:task[key] for key in ("run_id","step_instance_id","attempt_id","envelope_digest")}
command.update(schema_version="artifact-attachments/1",command_id="command:review",parent=input_ref,path="review.html")
command_file=project/"command.json"
command_file.write_text(json.dumps(command))
read("session","attach","--file",command_file)
(workspace/"review.html").unlink()
read("session","attach","--file",command_file)
command_file.write_text(json.dumps({**command,"command_id":"command:foreign","parent":by_target["design.md"]["ref"]}))
bad=subprocess.run([binary,"--project",authority,"--json","session","attach","--file",command_file],capture_output=True,text=True)
assert bad.returncode and json.loads(bad.stderr)["code"]=="invalid_attachment"
submission=read("session","submit","--template","--run",assisted_id)
submission["result"].update(verdict="pass",summary="Review completed")
if task.get("question_report")=="required": submission["answered_questions"]=[]
command_file.write_text(json.dumps(submission))
read("session","submit","--file",command_file)
read("run","drive",assisted_id)
assert read("run","status",assisted_id)["run"]["outcome"]=="succeeded"
review_index=read("artifact","attachments","--run",assisted_id)
review_rows={r["target"]:r for r in review_index["attach"]}
assert review_rows["review.html"]["attempt_id"]==task["attempt_id"] and review_rows["review.html"]["parent"]==input_ref
assert review_rows["design.md"]["ref"]["digest"]!=by_target["design.md"]["ref"]["digest"]
print(json.dumps({"run_id":assisted_id,"outcome":"succeeded","transport":"session attach","retry":"same command after file deletion","foreign_parent":"refused"}))

if len(sys.argv) == 4:
    monitor = subprocess.Popen([binary,"--project",authority,"monitor","--addr","127.0.0.1:0"],stderr=subprocess.PIPE,text=True)
    try:
        base = monitor.stderr.readline().split()[1]
        subprocess.run(["node",source/"test/e2e/attachments-browser.cjs",*sys.argv[2:],base,run_id,by_target["review.html"]["attempt_id"]],check=True,timeout=150)
    finally:
        monitor.terminate()
        monitor.wait(timeout=30)

(project/"rejected.csv").write_text("name,amount\nRejectFixture,1\n")
failed = cli("project","start","--launch","csv","--input","csv=rejected.csv","--allow-execution")
failed_id = failed["run_id"]
assert read("run","status",failed_id)["run"]["outcome"] == "rejected"
failed_rows = read("artifact","attachments","--run",failed_id)["attach"]
assert any(item.get("target")=="review.html" for item in failed_rows)
assert all(item.get("target")!="https://example.org/output" for item in failed_rows)
print(json.dumps({"run_id":failed_id,"outcome":"rejected","input_attachment":"retained","unaccepted_output":"hidden"}))
