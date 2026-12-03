#!/usr/bin/env python3
"""Keep the tagged-release publication contract explicit in GitHub Actions."""

from pathlib import Path
import re
import sys


ROOT = Path(__file__).resolve().parents[2]
WORKFLOWS = ROOT / ".github" / "workflows"
sys.path.insert(0, str(ROOT / "scripts"))
sys.path.insert(0, str(ROOT / "test" / "e2e"))
from release_checks import (E2E_BINARY_STEP, E2E_BUILD_STEP, E2E_CHECK_STEP,
                            E2E_COMPATIBILITY_STEPS, E2E_GROUPS, RACE_COVERAGE_STEP, RACE_PACKAGES,
                            RACE_SHARDS, RACE_STEP)
from run import GROUPS


def job_section(text: str, name: str) -> str:
    """Return the YAML block of one top-level job, up to the next job key."""
    marker = f"\n  {name}:\n"
    start = text.index(marker) + len(marker)
    lines = text[start:].split("\n")
    body = []
    for line in lines:
        if line and not line.startswith("   ") and line.startswith("  ") and line.rstrip().endswith(":"):
            break
        if line and not line.startswith(" "):
            break
        body.append(line)
    return "\n".join(body)


def step_section(job: str, name: str) -> str:
    marker = f"\n      - name: {name}\n"
    return job.partition(marker)[2].split("\n      - ", 1)[0]


def step_commands(job: str, name: str) -> list[str]:
    """Read the commands from a required step's inline or literal run value."""
    step = step_section(job, name)
    run = re.search(r"(?m)^        run: (.+)$", step)
    if not run or re.search(r"(?m)^        (if|continue-on-error):", step):
        return []
    if run[1] not in ("|", "|-"):
        return [run[1].strip()]

    commands = []
    pending = ""
    for line in step[run.end():].splitlines():
        if not line.strip():
            continue
        if not line.startswith("          "):
            break
        line = line.strip()
        if not pending and line.startswith("#"):
            continue
        if line.endswith("\\"):
            pending += line[:-1]
            continue
        commands.append(pending + line)
        pending = ""
    return commands


def main() -> int:
    release = (WORKFLOWS / "release.yml").read_text(encoding="utf-8")
    verify = (WORKFLOWS / "verify.yml").read_text(encoding="utf-8")
    required = (
        'tags: ["v[0-9]+.[0-9]+.[0-9]+"]',
        "permissions:\n  contents: read",
        "build-linux-amd64:",
        "build-darwin-arm64:",
        "runs-on: macos-15",
        'MACOSX_DEPLOYMENT_TARGET: "14.0"',
        "xcrun vtool -show-build release-inputs/prifly-darwin-arm64",
        'test "$(uname -s)" = Darwin',
        'test "$(uname -m)" = arm64',
        "CGO_ENABLED=1 GOOS=darwin GOARCH=arm64 go build",
        "CGO_ENABLED=1 GOOS=linux GOARCH=amd64 go build",
        "release-inputs/prifly-linux-amd64",
        "release-inputs/prifly-darwin-arm64",
        "--asset linux/amd64=release-inputs/prifly-linux-amd64",
        "--asset darwin/arm64=release-inputs/prifly-darwin-arm64",
        "--installer scripts/install.sh",
        "prifly-linux-amd64.tar.gz",
        "prifly-darwin-arm64.tar.gz",
        "release-manifest.json",
        "release-manifest.sig",
        "release-manifest.jcs.sig",
        'test -n "${PRIFLY_RELEASE_SIGNING_KEY:-}"',
        'test -n "${PRIFLY_RELEASE_PUBLIC_KEY:-}"',
        "secrets.PRIFLY_RELEASE_SIGNING_KEY",
        "vars.PRIFLY_RELEASE_PUBLIC_KEY",
        "environment: release",
        "GH_TOKEN: ${{ github.token }}",
        'gh release create "$GITHUB_REF_NAME" --verify-tag',
    )
    missing = [item for item in required if item not in release]
    if missing:
        print("release CI contract is incomplete:", *missing, sep="\n- ", file=sys.stderr)
        return 1
    if release.count("contents: write") != 1:
        print("exactly one job may hold contents: write", file=sys.stderr)
        return 1
    publish = job_section(release, "release")
    publish_required = (
        "needs: [build-linux-amd64, build-darwin-arm64]",
        "environment: release",
        "contents: write",
        "test -f release-inputs/prifly-linux-amd64",
        "test -f release-inputs/prifly-darwin-arm64",
        "gh release create",
    )
    missing = [item for item in publish_required if item not in publish]
    if missing:
        print("release publication job is incomplete:", *missing, sep="\n- ", file=sys.stderr)
        return 1
    for name in ("build-linux-amd64", "build-darwin-arm64"):
        if "secrets." in job_section(release, name):
            print(f"{name} must build without the signing secret", file=sys.stderr)
            return 1
    if 'tags-ignore: ["**"]' not in verify:
        print("verify workflow must run for branches and skip release tags", file=sys.stderr)
        return 1
    verify_routing = (
        "branches: [main]", "pull_request:", "fetch-depth: 0",
        "pull_request) scope=$(python3 -B scripts/test-changed.py --ci-route pr --committed",
        "push) scope=$(python3 -B scripts/test-changed.py --ci-route main --committed",
        "workflow_dispatch) scope=full",
        "if: steps.route.outputs.scope == 'full'",
        "if: steps.route.outputs.scope == 'docs'",
        'run: make check-fast CHECK_BASE="$DIFF_BASE" CHECK_COMMITTED=1',
        "cancel-in-progress: ${{ github.event_name == 'pull_request' }}",
        "|| github.sha }}",
    )
    affected = job_section(verify, "affected")
    final = job_section(verify, "checks")
    if (any(item not in verify for item in verify_routing)
        or "if: needs.preflight.outputs.scope == 'affected'" not in affected
        or 'run: make check-fast CHECK_BASE="$DIFF_BASE" CHECK_COMMITTED=1' not in affected
        or "if: always()" not in final
        or "needs: [preflight, affected, static, engine, packages]" not in final
        or 'affected:) expected="success:skipped:skipped:skipped"' not in final):
        print("verify must route ordinary changes through the shared selector and preserve full release dispatch",
              file=sys.stderr)
        return 1
    # The full gate is split into jobs; splitting must not drop a check.
    # Every target of ci-check runs in verify -- `test` as the engine shards
    # plus every other package -- and qualify runs race and the full e2e.
    makefile = (ROOT / "Makefile").read_text(encoding="utf-8")
    ci_check = next(line for line in makefile.splitlines() if line.startswith("ci-check:")).split(":", 1)[1].split()
    if not ci_check:
        print("Makefile ci-check lists no targets; nothing proves verify runs them", file=sys.stderr)
        return 1
    static = [line for line in verify.splitlines() if "run: make " in line and "test-" not in line]
    missing = [target for target in ci_check if target != "test" and not any(f" {target} " in line + " " for line in static)]
    shards = re.search(r"shard: \[([0-9, ]+)\]", verify)
    count = re.search(r"SHARDS=([0-9]+)", verify)
    if not shards or not count or [int(x) for x in shards.group(1).split(",")] != list(range(int(count.group(1)))):
        missing.append("test-shard over every shard 0..SHARDS-1")
    for needed in ("make test-rest", "make test-shard"):
        if needed not in verify:
            missing.append(needed)
    if missing:
        print("verify workflow drops everyday checks:", *missing, sep="\n- ", file=sys.stderr)
        return 1
    qualify = (WORKFLOWS / "qualify.yml").read_text(encoding="utf-8")
    if "workflow_dispatch:" not in qualify or "push:" in qualify:
        print("qualify workflow must be dispatched by hand and run the race detector and the full e2e", file=sys.stderr)
        return 1
    race = job_section(qualify, "race")
    race_rest = job_section(qualify, "race-rest")
    race_commands = (
        f"name: race ${{{{ matrix.package }}}} ${{{{ matrix.shard }}}}/{RACE_SHARDS}",
        f"package: [{', '.join(RACE_PACKAGES)}]",
        f"shard: [{', '.join(map(str, range(RACE_SHARDS)))}]",
    )
    run_race = (f'make race-shard GO="$(go env GOROOT)/bin/go" SHARDS={RACE_SHARDS} '
                'SHARD=${{ matrix.shard }} RACE_PACKAGE=${{ matrix.package }} | tee "$RUNNER_TEMP/race.jsonl"')
    coverage = (f'make race-shard-check GO="$(go env GOROOT)/bin/go" SHARDS={RACE_SHARDS} '
                'SHARD=${{ matrix.shard }} RACE_PACKAGE=${{ matrix.package }} RACE_LOG="$RUNNER_TEMP/race.jsonl"')
    make_coverage = re.search(r'(?m)^race-shard-check:\n\t([^\n]+)', makefile)
    flags = ' --race --shards $(SHARDS) --shard $(SHARD) --check-log "$(RACE_LOG)"'
    if ('$(GO_TEST_ENV) $(GO) test -race -timeout $(RACE_TIMEOUT) ./...' not in makefile
        or 'RACE_TEST := $(GO_TEST_ENV) $(GO) test -race -timeout $(RACE_TIMEOUT) -count=1 -json\n' not in makefile
        or f"RACE_SHARDED_PACKAGES := {' '.join(RACE_PACKAGES)}\n" not in makefile
        or not make_coverage or flags not in make_coverage[1]
        or any(item not in race for item in race_commands)
        or run_race not in step_commands(race, RACE_STEP)
        or coverage not in step_commands(race, RACE_COVERAGE_STEP)
        or "name: race other packages" not in race_rest
        or 'make race-rest GO="$(go env GOROOT)/bin/go" | tee "$RUNNER_TEMP/race.jsonl"' not in step_commands(race_rest, RACE_STEP)
        or any(f"- name: {RACE_STEP}\n        shell: bash" not in block for block in (race, race_rest))):
        print("qualify must execute all race shards and remaining packages with failure propagation", file=sys.stderr)
        return 1
    e2e_build = job_section(qualify, "e2e-build")
    e2e = job_section(qualify, "e2e")
    compatibility = job_section(qualify, "e2e-compatibility")
    artifact = "name: e2e-binary-${{ github.sha }}-${{ github.run_attempt }}"
    built = ("name: e2e build", f"- name: {E2E_BUILD_STEP}", "make build", artifact,
             "actions/upload-artifact@v4", "sha256sum prifly > binary.sha256", '"$GITHUB_SHA" > commit')
    consumed = (artifact, "actions/download-artifact@v4", f"- name: {E2E_BINARY_STEP}",
                'test "$(cat commit)" = "$GITHUB_SHA"', "sha256sum -c binary.sha256")
    e2e_steps = ("name: e2e ${{ matrix.group }}", f"group: [{', '.join(E2E_GROUPS)}]")
    run_e2e = 'sh test/e2e/run.sh "$RUNNER_TEMP/e2e-binary/prifly" --group ${{ matrix.group }}'
    attachments = ('PRIFLY_PRESTABLE_BINARY="$RUNNER_TEMP/prifly-prestable" python3 -B test/e2e/fixture_environment.py '
                   'python3 "$PWD/test/e2e/verify-attachments.py" "$RUNNER_TEMP/e2e-binary/prifly"')
    owner_attempts = ('python3 -B test/e2e/fixture_environment.py python3 "$PWD/test/e2e/verify-owner-attempt-recovery.py" '
                      '--binary "$RUNNER_TEMP/e2e-binary/prifly" --source-binary "$baseline/prifly"')
    if (tuple(GROUPS) != E2E_GROUPS
        or any(item not in e2e_build for item in built)
        or any(item not in block for block in (e2e, compatibility) for item in consumed)
        or any(item not in e2e for item in e2e_steps)
        or run_e2e not in step_commands(e2e, E2E_CHECK_STEP)
        or "name: e2e compatibility" not in compatibility
        or attachments not in step_commands(compatibility, E2E_COMPATIBILITY_STEPS[0])
        or owner_attempts not in step_commands(compatibility, E2E_COMPATIBILITY_STEPS[1])):
        print("qualify must execute all e2e groups and both compatibility checks with the shared binary", file=sys.stderr)
        return 1
    # Reuse may skip a batch only behind the exact-SHA evidence preflight.
    for name, workflow, jobs in (("verify", verify, ("static", "engine", "packages")),
                                 ("qualify", qualify, ("race", "race-rest", "e2e-build", "e2e", "e2e-compatibility"))):
        required = ("actions: read", "concurrency:", "expected_sha:", "force:", "type: boolean")
        if name == "qualify":
            required += ("group: ${{ github.workflow }}-${{ github.sha }}", "cancel-in-progress: false")
        if any(item not in workflow for item in required):
            print(name+" lacks safe exact-SHA serialization/inputs", file=sys.stderr)
            return 1
        preflight = job_section(workflow, "preflight")
        for item in ("GH_TOKEN: ${{ github.token }}", "EXPECTED_SHA: ${{ inputs.expected_sha }}", "FORCE_CHECKS: ${{ inputs.force }}",
                     "scripts/release_checks.py --preflight "+name, "execute: ${{ steps.check.outputs.execute }}", "source_run: ${{ steps.check.outputs.source_run }}"):
            if item not in preflight:
                print(name+" drops a preflight evidence boundary: "+item, file=sys.stderr)
                return 1
        for job in jobs:
            block = job_section(workflow, job)
            needs = "needs: [preflight, e2e-build]" if job in ("e2e", "e2e-compatibility") else "needs: preflight"
            if needs not in block or "if: needs.preflight.outputs.execute == 'true'" not in block:
                print(name+" has an unguarded or disabled batch job: "+job, file=sys.stderr)
                return 1
    if "make verify" in release or "make race" in release or "make e2e" in release or "make ci-check" in release:
        print("release repeats product tests", file=sys.stderr)
        return 1
    installer = (ROOT / "scripts" / "install.sh").read_text(encoding="utf-8")
    # A first install trusts HTTPS to GitHub and nothing else, so the one thing
    # it can still check is that the archive it received is the archive this
    # release published.
    installer_required = (
        "release-manifest.json",
        "does not match the digest this release published",
        "sha256",
    )
    missing = [item for item in installer_required if item not in installer]
    if missing:
        print("installer does not verify the release archive:", *missing, sep="\n- ", file=sys.stderr)
        return 1
    print("release CI contract is present")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
