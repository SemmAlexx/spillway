"""Explicitly curate only this project's synthetic native verification run."""
import argparse
import copy
import json
from pathlib import Path
import re

parser=argparse.ArgumentParser()
parser.add_argument('run_directory',type=Path)
parser.add_argument('--collector-log',type=Path,required=True)
args=parser.parse_args()
root=Path(__file__).resolve().parent.parent
proof=json.loads((args.run_directory/'verification.json').read_text())
snapshot=json.loads((args.run_directory/'snapshot.json').read_text())
assert proof['status']=='passed' and proof['protocol_fixture_used'] is False
assert snapshot['workspace']['provider']['kind']=='mlx'
trace=proof['healthy_trace_id']
log=args.collector_log.read_text()
blocks=re.split(r'(?=Span #\d+\n)',log)
observed=[]
for block in blocks:
 if re.search(r'Trace ID\s+: '+trace+r'\n',block):
  observed.append({'trace_id':trace,'span_id':re.search(r'\n    ID\s+: (\w+)',block)[1], 'name':re.search(r'\n    Name\s+: ([^\n]+)',block)[1]})
assert {'quota.admission','provider.primary','gateway.request'} <= {x['name'] for x in observed}
# Verify the actual wire output excludes the known synthetic prompt and any generated keys.
assert 'Explain in one sentence why retrying' not in log and 'spwy_' not in log and 'Authorization' not in log
proof['collector']={'version':'0.167.0','transport':'actual OTLP HTTP/protobuf to 127.0.0.1:8928/v1/traces','observed_spans':observed,'prompt_and_client_key_absent':True}
proof['checks'].append('actual_official_collector_received_native_trace_without_bodies_or_keys')
proof['native_check_count']=len(proof['checks'])
(root/'docs/NATIVE_VERIFICATION.json').write_text(json.dumps(proof,indent=2)+'\n')
ids={r['project_id'] for r in snapshot['receipts'].values()}
default_pid=snapshot['receipts'][snapshot['default_request_id']]['project_id']
snapshot['workspace']['projects']=sorted([p for p in snapshot['workspace']['projects'] if p['id'] in ids],key=lambda p:p['id']!=default_pid)
snapshot['workspace']['audit']=[a for a in snapshot['workspace']['audit'] if a['project_id'] in ids]
snapshot['curation']={'scope':'Only original synthetic prompts and model output from the native verification script. No customer data.','read_only':True,'inference_hosted':False}
assert all(r['state']!='running' and r['held']==0 for r in snapshot['receipts'].values())
out=root/'showcase';(out/'evidence').mkdir(parents=True,exist_ok=True)
(out/'snapshot.json').write_text(json.dumps(snapshot,indent=2)+'\n')
for rid,original in snapshot['receipts'].items():
 receipt=copy.deepcopy(original);receipt['answer']=''
 data={'receipt':receipt,'privacy':'Prompt bodies, response text and authorization keys are excluded from this export.','accounting':'Quota units are local controls, not an upstream currency invoice.'}
 (out/'evidence'/f'{rid}.json').write_text(json.dumps(data,indent=2)+'\n')
print({'native_checks':len(proof['checks']),'actual_collector_spans':len(observed),'curated_receipts':len(snapshot['receipts'])})
