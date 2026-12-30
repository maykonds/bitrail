"""Test local skill publishing in a disposable repository."""
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

SCRIPT = Path(__file__).resolve().parents[1] / "skills/br-specialize/scripts/specialize.py"
NAME = "br-local-sync"


class SpecializeTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        subprocess.run(["git", "init", "-q", str(self.root)], check=True)
        self.source = self.root / "sync.py"
        self.source.write_text("def sync(): return 1")
        (self.root / "test_sync.py").write_text("from sync import sync")
        (self.root / ".env").write_text("ignored")
        self.recipe = self.root / ".bitrail/specialists" / (NAME + ".json")
        self.recipe.parent.mkdir(parents=True)
        self.data = dict(description="Use when changing offline sync retries.",
                         evidence=["sync.py", "test_sync.py"], steps=["Trace sync()."],
                         pitfalls=["Check duplicate writes."], verify=["python -m unittest"])
        self.recipe.write_text(json.dumps(self.data))
        self.targets = [self.root / base / "skills" / NAME / "SKILL.md" for base in (".agents", ".claude")]

    def invoke(self, *args, ok=True):
        result = subprocess.run([sys.executable, str(SCRIPT), *args], cwd=self.root,
                                encoding="utf-8", capture_output=True)
        self.assertEqual(result.returncode == 0, ok, result.stderr + result.stdout)
        return result.stdout

    def test_discovery(self):
        report = json.loads(self.invoke("scan"))
        self.assertEqual(report["files"], 2)
        self.assertEqual(report["areas"][0]["tests"], ["test_sync.py"])
        self.invoke("preview")
        self.assertFalse(self.targets[0].exists())

    def test_refresh(self):
        self.invoke("publish")
        first, second = self.targets
        self.assertEqual(first.read_bytes(), second.read_bytes())
        self.assertIn("up to date", self.invoke("publish"))
        self.source.write_text("def sync(): return 2")
        self.invoke("check", ok=False)
        self.invoke("publish", ok=False)
        self.invoke("publish", "--reviewed")
        self.invoke("check")
        first.unlink()
        second.write_text("custom instructions")
        self.invoke("publish", "--reviewed", ok=False)
        self.assertFalse(first.exists())
        self.assertEqual(second.read_text(), "custom instructions")

    def test_missing_recipe(self):
        self.invoke("publish")
        self.recipe.unlink()
        self.invoke("check", ok=False)
        self.assertTrue(all(p.is_file() for p in self.targets))

    def test_invalid_evidence(self):
        for path in ("../sync.py", "C:/escape", ".env", "absent.py", "sync.py"):
            self.data["evidence"] = ["sync.py", path]
            self.recipe.write_text(json.dumps(self.data))
            self.invoke("publish", ok=False)
        self.assertFalse(self.targets[0].exists())

    def test_edited_generated_file(self):
        self.invoke("publish")
        first = self.targets[0]
        changed = first.read_text().replace("Trace sync()", "Custom step")
        first.write_text(changed)
        self.invoke("publish", "--reviewed", ok=False)
        self.assertEqual(first.read_text(), changed)


if __name__ == "__main__":
    unittest.main()
