import tempfile, unittest
from pathlib import Path

import checkpoint_archive


class CheckpointSkipTest(unittest.TestCase):
    def test_keeps_text_state_and_drops_bulk(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            for name in ('task/REPORT.md', 'task/MANIFEST.csv', 'task/res/web/a.lua', 'task/renders/a.png',
                         'task/res/web/a.csb', 'task/scratch/note.md', 'task/01.events.jsonl', 'task/big.json'):
                (root / name).parent.mkdir(parents=True, exist_ok=True)
                (root / name).write_text('x')
            (root / 'task/big.json').write_bytes(b'x' * (checkpoint_archive.LARGEST_FILE_BYTES + 1))
            kept = sorted(name for name, _ in checkpoint_archive.work_files([f'lane={root}']))
            self.assertEqual(kept, ['lane/task/MANIFEST.csv', 'lane/task/REPORT.md', 'lane/task/res/web/a.lua'])


class PruneOldTest(unittest.TestCase):
    def test_keeps_newest_and_pinned(self):
        import os, sys
        sys.path.insert(0, str(Path(__file__).resolve().parents[1] / 'work/workspace_tools'))
        import checkpoint_layout
        with tempfile.TemporaryDirectory() as directory:
            workspace = Path(directory)
            folder = workspace / 'checkpoints/old/NODE'
            folder.mkdir(parents=True)
            for number in range(14):
                stem = f'gxb1-node-r{number:02d}-cumulative-checkpoint'
                for suffix in ('.zip', '.sha256', '.verification.json'):
                    (folder / (stem + suffix)).write_text('x')
                    os.utime(folder / (stem + suffix), (number, number))
            pinned = 'gxb1-node-r00-cumulative-checkpoint.zip'
            result = checkpoint_layout.prune_old(workspace, 'NODE', keep=10, pins={pinned})
            self.assertEqual(len(result['deleted']), 3)
            remaining = sorted(p.name for p in folder.glob('*.zip'))
            self.assertEqual(len(remaining), 11)
            self.assertIn(pinned, remaining)
            self.assertEqual(len(list(folder.iterdir())), 33)


if __name__ == '__main__':
    unittest.main()
