"""Guard the SDK's MCP classifications and the version advertised to services."""

import importlib.util
import io
import json
import pathlib
import tempfile
import unittest
from contextlib import redirect_stderr
from unittest.mock import patch

HERE = pathlib.Path(__file__).resolve().parent
_spec = importlib.util.spec_from_file_location("check_spec", HERE / "check-spec.py")
check_spec = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(check_spec)


class CheckSpecTests(unittest.TestCase):
    def setUp(self):
        manifest = (HERE.parent / "spec/mcp/tools.json").read_text(encoding="utf-8")
        self.tools = json.loads(manifest)["tools"]

    def reject(self, func, value, message):
        errors = io.StringIO()
        with redirect_stderr(errors), self.assertRaises(SystemExit):
            func(value)
        self.assertIn(message, errors.getvalue())

    def test_plan_writes_cannot_be_relabelled_as_reads(self):
        check_spec.check_mcp_effects(self.tools)
        for name in ("create_plan", "append_step_to_plan", "finalize_plan",
                     "apply_plan", "apply_plan_after_approval"):
            with self.subTest(name=name):
                tool = next(t for t in self.tools if t["name"] == name)
                with patch.dict(tool["annotations"], readOnlyHint=True), \
                        patch.dict(tool["kubuddy"], kind="read", requiresApproval=False, dangerLevel="LOW"):
                    self.reject(check_spec.check_mcp_effects, self.tools, name)
                self.reject(check_spec.check_mcp_effects, [t for t in self.tools if t != tool], name)

    def test_plan_execution_keeps_approval_and_high_risk(self):
        for tool in self.tools:
            if tool["name"] not in ("apply_plan", "apply_plan_after_approval"):
                continue
            for change in ({"requiresApproval": False}, {"requiresApproval": 1}, {"dangerLevel": "LOW"}):
                with self.subTest(tool=tool["name"], change=change), patch.dict(tool["kubuddy"], **change):
                    self.reject(check_spec.check_mcp_effects, self.tools, tool["name"])

    def test_read_only_hint_is_an_explicit_boolean_matching_kind(self):
        tool = next(t for t in self.tools if t["kubuddy"]["kind"] == "write")
        for annotations in ({}, {"readOnlyHint": 0}, {"readOnlyHint": True}):
            with self.subTest(annotations=annotations), patch.dict(tool, annotations=annotations):
                self.reject(check_spec.check_mcp_effects, self.tools, tool["name"])

    def test_go_tag_must_match_client_identity(self):
        with tempfile.TemporaryDirectory() as tmp, patch.object(check_spec, "REPO_ROOT", pathlib.Path(tmp)):
            source = pathlib.Path(tmp) / "go/internal/sdkhttp/client.go"
            source.parent.mkdir(parents=True)
            source.write_text('const Version = "1.2.3"\n', encoding="utf-8")
            for ref in ("refs/heads/main", "refs/tags/v1.2.4", "refs/tags/go/v1.2.3"):
                check_spec.check_go_release(ref)
            self.reject(check_spec.check_go_release, "refs/tags/go/v1.2.4", "sdkhttp.Version")


if __name__ == "__main__":
    unittest.main()
