import importlib.util
import json
import tempfile
import unittest
from pathlib import Path
from unittest.mock import Mock


source = Path(__file__).resolve().parents[1] / "retain-research-images.py"
spec = importlib.util.spec_from_file_location("retention", source)
retention = importlib.util.module_from_spec(spec)
spec.loader.exec_module(retention)
repo = retention.REPOSITORY


def digest(number):
    return f"sha256:{number:064x}"


def ref(number):
    return f"{repo}@{digest(number)}"


class RetentionTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.current = self.release("active", ref(4))
        self.previous = self.release("previous", ref(3))

    def release(self, name, image):
        path = self.root / name
        path.mkdir()
        (path / "images.env").write_text(f"RESEARCH_IMAGE={image}\n")
        return path

    def test_removes_only_unused_research_refs(self):
        # Docker's containerd store lists digest-only pulls with Tag=<none>.
        images = [(repo, "<none>", n) for n in range(5)]
        images += [(repo, "old", 1), (repo + "-other", "<none>", 5)]
        removed = []

        def docker(*args):
            if args[:2] == ("image", "inspect"):
                return {ref(3): digest(3), ref(4): digest(4)}[args[-1]]
            if args[:2] == ("image", "ls"):
                return "\n".join(json.dumps(dict(Repository=r, Tag=t, Digest=digest(n), ID=digest(n)))
                                 for r, t, n in images)
            if args[:2] == ("container", "ls"):
                self.assertIn("--all", args)
                return "running\nstopped"
            if args[:2] == ("container", "inspect"):
                return "true " + digest(4) if args[-1] == "running" else digest(4) + "\n" + digest(2)
            self.assertEqual(args[:3], ("image", "rm", "--no-prune"))
            number = {repo + ":old": 1, ref(0): 0}[args[-1]]
            removed.append(args[-1])
            images[:] = [row for row in images if row[2] != number]  # Docker also untags the digest.

        for _ in range(2):
            retention.retain(self.current, self.previous, "running", docker)
        self.assertEqual(removed, [repo + ":old", ref(0)])
        self.assertEqual((self.current / retention.ROLLBACK_FILE).read_text().strip(), ref(3))

    def test_repeated_digest_carries_previous_distinct_digest(self):
        (self.previous / retention.ROLLBACK_FILE).write_text(ref(1))
        self.assertEqual(retention.rollback_image(self.previous, ref(3)), ref(1))

    def test_distinguishes_first_install_from_unknown_legacy_history(self):
        self.assertEqual(retention.rollback_image(None, ref(4)), "")
        self.assertIsNone(retention.rollback_image(self.previous, ref(3)))
        (self.previous / retention.ROLLBACK_FILE).write_text("\n")
        self.assertEqual(retention.rollback_image(self.previous, ref(3)), "")

    def test_mismatch_or_missing_rollback_stops_before_cleanup(self):
        cases = [([digest(4), "true " + digest(2)], ValueError),
                 ([digest(4), "true " + digest(4), RuntimeError("missing image")], RuntimeError)]
        for replies, error in cases:
            with self.subTest(error=error):
                docker = Mock(side_effect=replies)
                with self.assertRaises(error):
                    retention.retain(self.current, self.previous, "running", docker)
                self.assertEqual(docker.call_count, len(replies))
                self.assertFalse((self.current / retention.ROLLBACK_FILE).exists())

    def test_rejects_other_repositories_in_manifest(self):
        other = self.release("unrelated", ref(3).replace("-research", "-api"))
        with self.assertRaises(ValueError):
            retention.rollback_image(other, ref(4))
