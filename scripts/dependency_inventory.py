"""Inventory exact installed dependencies and preserve upstream license texts."""
import importlib.metadata as metadata
import json
import os
from pathlib import Path
import subprocess
from packaging.requirements import Requirement
from packaging.utils import canonicalize_name

ROOT=Path(__file__).resolve().parent.parent
notices=['Spillway 1.0 — third-party notices',
 'Original source, UI and synthetic demonstration inputs are MIT, copyright 2026 SemmAlexx.',
 'Dependencies keep their upstream terms. Runtime dependencies, model weights, Go toolchain and Collector binaries are not redistributed in source archives.',
 'The public JavaScript bundle includes the browser production packages listed below.']
records={'browserProduction':[],'pythonProviderRuntime':[],'goModules':[]}
missing=[]

def licenses(label, paths):
 texts=[p.read_text(errors='replace') for p in paths if p.is_file()]
 if not texts: missing.append(label)
 notices.extend(['\n'+'='*70,label,*texts])

lock=json.loads((ROOT/'frontend/package-lock.json').read_text())
for key,pkg in lock['packages'].items():
 if not key or pkg.get('dev'):continue
 name=key.split('node_modules/')[-1]
 records['browserProduction'].append({'name':name,'version':pkg['version'],'license':pkg.get('license','inspect notices')})
 licenses(f'Browser production: {name} {pkg["version"]}',[p for p in (ROOT/'frontend'/key).iterdir() if p.is_file() and p.name.lower().startswith(('license','copying','notice'))])
seen=set()
def visit(name):
 name=canonicalize_name(name)
 if name in seen:return
 seen.add(name);dist=metadata.distribution(name);info=dist.metadata
 records['pythonProviderRuntime'].append({'name':info['Name'],'version':dist.version,'license':info.get('License-Expression') or (info.get('License') or 'inspect notices').splitlines()[0][:150]})
 paths=[dist.locate_file(f) for f in dist.files or [] if '.dist-info/' in str(f) and any(x in str(f).lower() for x in ['license','copying','notice']) and not str(f).endswith('.py')]
 if not paths:
  fallback=ROOT/'third_party/licenses'/f'{name}-LICENSE.txt'
  if fallback.is_file():paths=[fallback]
 licenses(f'Optional Python provider: {info["Name"]} {dist.version}', paths)
 for item in dist.requires or []:
  req=Requirement(item)
  if req.marker is None or req.marker.evaluate({'extra':''}):visit(req.name)
for name in ['fastapi','uvicorn','mlx-lm']:visit(name)
go=os.environ.get('GO','go')
raw=subprocess.check_output([go,'list','-m','-json','all'],cwd=ROOT,text=True)
decoder=json.JSONDecoder(); modules=[]
while raw.strip():
 item,end=decoder.raw_decode(raw.lstrip());raw=raw.lstrip()[end:];modules.append(item)
for mod in modules:
 if mod.get('Main'):continue
 name=mod['Path'];directory=Path(mod['Dir']) if mod.get('Dir') else None
 if not directory:
  item=json.loads(subprocess.check_output([go,'mod','download','-json',name+'@'+mod['Version']],cwd=ROOT,text=True));directory=Path(item['Dir'])
 files=[p for p in directory.iterdir() if p.is_file() and p.name.lower().startswith(('license','copying','notice'))]
 records['goModules'].append({'name':name,'version':mod['Version'],'license':'Exact upstream texts in THIRD_PARTY_NOTICES.txt'})
 licenses(f'Go module: {name} {mod["Version"]}',files)
notices.extend(['\n'+'='*70,'Optional checkpoint: mlx-community/Qwen3-1.7B-4bit',
 'Revision 3b1b1768f8f8cf8351c712464f906e86c2b8269e; Apache-2.0 according to the pinned model card. No model weights are included.',
 'https://huggingface.co/mlx-community/Qwen3-1.7B-4bit/blob/3b1b1768f8f8cf8351c712464f906e86c2b8269e/README.md',
 'OpenTelemetry Collector 0.167.0 (Apache-2.0) is an optional separately installed verification tool; no Collector binary is redistributed.',
 'SQLite is public domain; the go-sqlite3 binding is MIT. See its included upstream license text.'])
if missing:raise RuntimeError('Missing upstream license texts: '+', '.join(missing))
for key in records:records[key]=sorted(records[key],key=lambda x:x['name'].lower())
(ROOT/'docs/DEPENDENCY_INVENTORY.json').write_text(json.dumps(records,indent=2)+'\n')
(ROOT/'THIRD_PARTY_NOTICES.txt').write_text('\n\n'.join(notices)+'\n')
print({k:len(v) for k,v in records.items()})
