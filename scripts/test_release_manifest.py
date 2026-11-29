"""The private build manifest records the files compiled into the binary."""

import importlib.util
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location("private_release", Path(__file__).with_name("release.py"))
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)


class SourceManifest(unittest.TestCase):
    def test_embed_only_changes_are_included(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            for name in ("go.mod", "go.sum", "Makefile", "scripts/release.py", "scripts/check-schema.py"):
                path = root / name
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text("")
            packages = []
            embedded = []
            for directory, relative in (("assets", "readme/logo.jpg"), ("cmd/prifly", "monitor.js"),
                                        ("examples", "operations/commands.md")):
                path = root / directory / relative
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text("before")
                embedded.append(path)
                packages.append({"Dir": str(root / directory), "Module":{"Main":True}, "EmbedFiles":[relative]})
            metadata = "\n".join(json.dumps(pkg) for pkg in packages).encode()
            with patch.object(module, "run", return_value=metadata):
                before = module.source_manifest(root)
                for path in embedded:
                    with self.subTest(path=path.name):
                        path.write_text("after")
                        after = module.source_manifest(root)
                        name = path.relative_to(root).as_posix()
                        self.assertNotEqual(before.get(name), after.get(name))
                        path.write_text("before")


if __name__ == "__main__":
    unittest.main()
