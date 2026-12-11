"""Verify locally supplied checkpoint files before claiming the pinned identity."""
import hashlib
import json
from pathlib import Path

def verify_checkpoint(directory):
    manifest=json.loads((Path(__file__).resolve().parent.parent/'config/checkpoint-manifest.json').read_text())
    for item in manifest['files']:
        path=Path(directory)/item['file']
        if not path.is_file() or path.stat().st_size!=item['bytes']:
            raise ValueError('Checkpoint does not match the pinned manifest: '+item['file'])
        digest=hashlib.sha256()
        with path.open('rb') as source:
            for chunk in iter(lambda:source.read(1024*1024),b''):
                digest.update(chunk)
        if digest.hexdigest()!=item['sha256']:
            raise ValueError('Checkpoint checksum mismatch: '+item['file'])
    return manifest
