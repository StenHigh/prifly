"""The real workflow contract must reject lost jobs and unsafe skip paths."""
import contextlib
import importlib.util
import io
from pathlib import Path
import shutil
import tempfile
import unittest
from unittest.mock import patch

ROOT=Path(__file__).resolve().parents[1]
s=importlib.util.spec_from_file_location('guard',ROOT/'test/e2e/verify-release-ci.py')
guard=importlib.util.module_from_spec(s);s.loader.exec_module(guard)


class Contract(unittest.TestCase):
    def setUp(self):
        self.temp=tempfile.TemporaryDirectory();self.addCleanup(self.temp.cleanup);self.root=Path(self.temp.name)
        for path in ['Makefile','scripts/install.sh','.github/workflows/verify.yml','.github/workflows/qualify.yml','.github/workflows/release.yml']:
            dst=self.root/path;dst.parent.mkdir(parents=True,exist_ok=True);shutil.copyfile(ROOT/path,dst)
    def check(self):
        with patch.object(guard,'ROOT',self.root),patch.object(guard,'WORKFLOWS',self.root/'.github/workflows'),contextlib.redirect_stdout(io.StringIO()),contextlib.redirect_stderr(io.StringIO()):
            return guard.main()
    def mutate(self,path,old,new):
        p=self.root/path;s=p.read_text();self.assertIn(old,s);p.write_text(s.replace(old,new,1))
    def test_real_workflows_pass(self):self.assertEqual(self.check(),0)
    def test_batch_job_cannot_bypass_preflight(self):
        self.mutate('.github/workflows/verify.yml',"if: needs.preflight.outputs.execute == 'true'","if: false")
        self.assertEqual(self.check(),1)
    def test_lost_shard_fails(self):
        self.mutate('.github/workflows/verify.yml','shard: [0, 1, 2]','shard: [0, 1]');self.assertEqual(self.check(),1)
    def test_manual_verify_cannot_choose_docs(self):
        self.mutate('.github/workflows/verify.yml', 'workflow_dispatch) scope=full', 'workflow_dispatch) scope=docs')
        self.assertEqual(self.check(), 1)
    def test_pr_must_run_affected_check(self):
        self.mutate('.github/workflows/verify.yml', 'affected:) expected="success:', 'affected:) expected="skipped:')
        self.assertEqual(self.check(), 1)
    def test_branch_pushes_do_not_duplicate_pr_checks(self):
        self.mutate('.github/workflows/verify.yml', 'branches: [main]', 'branches: ["**"]')
        self.assertEqual(self.check(), 1)
    def test_full_e2e_and_race_stay_required(self):
        self.mutate('.github/workflows/qualify.yml','sh test/e2e/run.sh','make test-changed');self.assertEqual(self.check(),1)
    def test_race_matrix_cannot_lose_a_shard(self):
        self.mutate('.github/workflows/qualify.yml','shard: [0, 1, 2]','shard: [0, 1]');self.assertEqual(self.check(),1)
    def test_race_recipe_cannot_drop_race_instrumentation(self):
        self.mutate('Makefile','test -race -timeout $(RACE_TIMEOUT) -count=1','test -timeout $(RACE_TIMEOUT) -count=1');self.assertEqual(self.check(),1)
    def test_race_coverage_must_use_the_matrix_shard(self):
        self.mutate('.github/workflows/qualify.yml','RACE_LOG="$RUNNER_TEMP/race.jsonl"','RACE_LOG=/dev/null');self.assertEqual(self.check(),1)
    def test_race_coverage_command_cannot_be_replaced_by_a_yaml_comment(self):
        self.mutate('.github/workflows/qualify.yml',
                    '        run: make race-shard-check',
                    '        run: true\n        # run: make race-shard-check')
        self.assertEqual(self.check(), 1)
    def test_race_rest_cannot_be_skipped(self):
        self.mutate('.github/workflows/qualify.yml','make race-rest','make test-rest');self.assertEqual(self.check(),1)
    def test_race_pipeline_propagates_failure(self):
        self.mutate('.github/workflows/qualify.yml','shell: bash','shell: sh');self.assertEqual(self.check(),1)
    def test_e2e_compatibility_remains_required(self):
        self.mutate('.github/workflows/qualify.yml','Resume accepted owner attempts recorded by Core v0.13.107','Other check');self.assertEqual(self.check(),1)
    def test_e2e_compatibility_step_must_invoke_the_scenario(self):
        self.mutate('.github/workflows/qualify.yml','test/e2e/verify-owner-attempt-recovery.py','test/e2e/noop.py');self.assertEqual(self.check(),1)
    def test_attachment_command_cannot_be_commented_out(self):
        self.mutate('.github/workflows/qualify.yml',
                    '          PRIFLY_PRESTABLE_BINARY=',
                    '          # PRIFLY_PRESTABLE_BINARY=')
        self.assertEqual(self.check(), 1)
    def test_owner_recovery_command_cannot_be_commented_out(self):
        command = ('          python3 -B test/e2e/fixture_environment.py python3 \\\n'
                   '            "$PWD/test/e2e/verify-owner-attempt-recovery.py" \\\n'
                   '            --binary "$RUNNER_TEMP/e2e-binary/prifly" --source-binary "$baseline/prifly"')
        self.mutate('.github/workflows/qualify.yml', command,
                    '\n'.join('          # ' + line.strip() for line in command.splitlines()))
        self.assertEqual(self.check(), 1)
    def test_e2e_group_matrix_cannot_lose_a_group(self):
        self.mutate('.github/workflows/qualify.yml','workflow-composition, unified','workflow-composition');self.assertEqual(self.check(),1)
    def test_e2e_group_must_check_shared_binary(self):
        self.mutate('.github/workflows/qualify.yml','sha256sum -c binary.sha256','true');self.assertEqual(self.check(),1)
    def test_sha_binding_and_serialization_cannot_disappear(self):
        self.mutate('.github/workflows/qualify.yml','EXPECTED_SHA: ${{ inputs.expected_sha }}','EXPECTED_SHA: ignored');self.assertEqual(self.check(),1)
    def test_release_never_repeats_product_tests(self):
        p=self.root/'.github/workflows/release.yml';p.write_text(p.read_text()+'\n# make race\n');self.assertEqual(self.check(),1)


if __name__=='__main__':unittest.main()
