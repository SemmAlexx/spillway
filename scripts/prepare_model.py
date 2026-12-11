"""Optional original upstream checkpoint; weights stay private and outside release archives."""
import argparse
from pathlib import Path

from huggingface_hub import snapshot_download
from checkpoint import verify_checkpoint

parser = argparse.ArgumentParser()
parser.add_argument('--directory', type=Path, default=Path('.models/qwen3-1.7b'))
args = parser.parse_args()
snapshot_download(repo_id='mlx-community/Qwen3-1.7B-4bit',
    revision='3b1b1768f8f8cf8351c712464f906e86c2b8269e', local_dir=args.directory,
    allow_patterns=['*.json', '*.safetensors', '*.txt', '*.jinja', 'README.md', 'LICENSE*'])
verify_checkpoint(args.directory)
print('Pinned local checkpoint prepared. It is not included in the source release.')
