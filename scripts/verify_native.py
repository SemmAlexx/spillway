"""Exercise real local model HTTP, crash recovery and OTLP without paid services.
Run only after starting scripts/local_model.py on 8911 and the Collector on 8928.
Creates its own gateway child/SQLite workspace, never prints or exports client secrets.
"""
import http.client
import json
import os
from pathlib import Path
import socket
import subprocess
import time
import urllib.error
import urllib.request

ROOT = Path(__file__).resolve().parent.parent
OUT = ROOT / '.artifacts' / os.environ.get('SPILLWAY_NATIVE_RUN','native-audit')
OUT.mkdir(parents=True, exist_ok=True)
BASE = 'http://127.0.0.1:8862'
for port in (8862, 8863):
    with socket.socket() as sock:
        sock.bind(('127.0.0.1', port))
if (OUT / 'workspace.sqlite').exists():
    raise SystemExit('Use a fresh native-audit directory; existing evidence is preserved.')
proc = None
cookie = ''
csrf = ''
checks = []


def request(path, body=None, method='GET', token=None, port=8862):
    data = None if body is None else json.dumps(body).encode()
    headers = {'Content-Type': 'application/json'}
    if port == 8862 and method != 'GET':
        headers.update({'Cookie': cookie, 'X-Spillway-CSRF': csrf})
    if token:
        headers['Authorization'] = 'Bearer ' + token
    req = urllib.request.Request(f'http://127.0.0.1:{port}'+path, data, headers, method=method)
    try:
        with urllib.request.urlopen(req, timeout=30) as r:
            raw = r.read()
            return r.status, dict(r.headers), json.loads(raw) if 'application/json' in r.headers.get('Content-Type','') else raw.decode()
    except urllib.error.HTTPError as e:
        raw = e.read().decode()
        return e.code, dict(e.headers), json.loads(raw) if 'application/json' in e.headers.get('Content-Type','') else raw


def start():
    global proc, cookie, csrf
    proc = subprocess.Popen([str(ROOT / '.artifacts/bin/spillway'), '--admin-port', '8862', '--client-port', '8863',
        '--data', str(OUT/'workspace.sqlite'), '--provider-kind', 'mlx', '--otlp', 'http://127.0.0.1:8928'],
        cwd=ROOT, stdout=subprocess.DEVNULL, stderr=(OUT/'gateway.log').open('ab'))
    for _ in range(100):
        if proc.poll() is not None:
            raise RuntimeError('Native gateway child stopped before readiness.')
        try:
            status, headers, session = request('/api/session')
            if status == 200:
                cookie = headers['Set-Cookie'].split(';')[0]
                csrf = session['csrf']
                return
        except OSError:
            pass
        time.sleep(.05)
    raise RuntimeError('Native gateway child failed readiness.')


def check(name, condition):
    assert condition, name
    checks.append(name)


chat = {'model':'local-qwen', 'stream':True, 'max_tokens':96,
        'messages':[{'role':'user','content':'Explain in one sentence why retrying after streamed content can mix two answers.'}]}


def stream(project, scenario='healthy', idem='', bypass=True):
    status, headers, body = request('/api/playground', {'project_id':project['id'], 'chat':chat,
        'scenario':scenario, 'idempotency_key':idem, 'bypass_cache':bypass}, 'POST')
    rid = headers.get('X-Spillway-Request-Id') or headers.get('X-Spillway-Request-ID')
    if not rid and isinstance(body, dict):
        rid = body.get('error',{}).get('request_id')
    receipt = request('/api/requests/'+rid)[2] if rid else None
    return status, headers, body, receipt


try:
    start()
    health = request('/api/health')[2]
    check('actual_mlx_adapter_and_pinned_model', health['provider']['ready'] and health['provider']['kind']=='mlx' and health['provider']['revision']=='3b1b1768f8f8cf8351c712464f906e86c2b8269e')
    policy = {'daily_units':10000,'max_output':128,'concurrent':2,'requests_per_minute':120,
              'timeout_ms':20000,'cache_seconds':300,'fallback':True}
    created = request('/api/projects', {'name':'Streaming reliability lab','policy':policy}, 'POST')[2]
    project, key = created['project'], created['key']
    healthy = stream(project, bypass=False)[3]
    check('actual_model_completed_with_usage', healthy['state']=='completed' and len(healthy['answer'])>20 and healthy['attempts'][0]['usage_known'] and healthy['accounted']>0)
    # Let the actual batch exporter deliver the completed native trace before the later SIGKILL.
    time.sleep(1.2)
    cached = stream(project, bypass=False)[3]
    check('cache_no_attempt_or_new_charge', cached['cache_from']==healthy['id'] and cached['accounted']==0 and cached['attempts']==[])
    fallback = stream(project, 'unavailable')[3]
    check('pre_content_503_fallback_reserves_and_accounts_both', fallback['state']=='completed' and len(fallback['attempts'])==2 and fallback['attempts'][0]['http_status']==503 and fallback['attempts'][0]['accounted']==304 and fallback['attempts'][1]['usage_known'])
    partial = stream(project, 'interrupt')[3]
    check('partial_real_model_text_no_fallback', partial['state']=='interrupted' and len(partial['attempts'])==1 and partial['answer'] and partial['accounted']==304)
    missing = stream(project, 'missing_usage')[3]
    check('missing_usage_full_reservation', missing['state']=='completed' and missing['accounted']==304 and not missing['attempts'][0]['usage_known'])
    first = stream(project, idem='native_replay_001')[3]
    replay = stream(project, idem='native_replay_001')[3]
    check('idempotent_replay_keeps_original_receipt_and_attempt', replay['id']==first['id'] and replay['replays']==1 and len(replay['attempts'])==1 and replay['spans']==first['spans'])
    check('valid_client_key_authorizes_own_receipt', request('/v1/requests/'+healthy['id'],token=key,port=8863)[0]==200)
    check('client_port_does_not_expose_operator', request('/api/workspace',token=key,port=8863)[0]==404)
    rotated = request('/api/projects/'+project['id']+'/rotate-key', {'version':1,'note':'Native audit: verify revocation of the earlier client key.'}, 'POST')[2]
    check('old_client_key_revoked', request('/v1/requests/'+healthy['id'],token=key,port=8863)[0]==401)
    check('replacement_client_key_scoped', request('/v1/requests/'+healthy['id'],token=rotated['key'],port=8863)[0]==200)
    tight = request('/api/projects', {'name':'Admission boundary','policy':dict(policy,daily_units=100)}, 'POST')[2]['project']
    status, _, _, blocked = stream(tight)
    check('quota_block_before_upstream', status==429 and blocked['state']=='blocked' and blocked['accounted']==0 and not blocked['attempts'])
    updated = request('/api/projects/'+project['id']+'/policy', {'version':2,'policy':policy,'note':'Native audit: reviewed cache and retry accounting.','resume':False}, 'PUT')[2]
    check('reasoned_versioned_policy_review', updated['version']==3)
    check('stale_policy_conflicts', request('/api/projects/'+project['id']+'/policy', {'version':2,'policy':policy,'note':'Stale operator edit should be refused.','resume':False}, 'PUT')[0]==409)
    # Read the initial streamed bytes, then close the real client connection.
    conn = http.client.HTTPConnection('127.0.0.1',8862,timeout=10)
    body = {'project_id':project['id'],'chat':chat,'scenario':'slow','bypass_cache':True}
    conn.request('POST','/api/playground', json.dumps(body), {'Content-Type':'application/json','Cookie':cookie,'X-Spillway-CSRF':csrf})
    resp = conn.getresponse(); cancel_id = resp.getheader('X-Spillway-Request-ID')
    resp.read(1); resp.close(); conn.close()
    for _ in range(100):
        cancelled = request('/api/requests/'+cancel_id)[2]
        if cancelled['state']!='running': break
        time.sleep(.03)
    check('real_client_disconnect_releases_hold', cancelled['state']=='cancelled' and cancelled['accounted']==304 and cancelled['held']==0)
    before = request('/api/requests/'+healthy['id'])[2]
    conn = http.client.HTTPConnection('127.0.0.1',8862,timeout=10)
    conn.request('POST','/api/playground', json.dumps(dict(body,idempotency_key='native_crash_001')), {'Content-Type':'application/json','Cookie':cookie,'X-Spillway-CSRF':csrf})
    resp = conn.getresponse(); crash_id = resp.getheader('X-Spillway-Request-ID')
    active = request('/api/requests/'+crash_id)[2]
    check('durable_hold_before_process_kill', active['state']=='running' and active['held']==304)
    # Kill only the child this script created; never discover or kill another app.
    proc.kill(); proc.wait(timeout=10); resp.close(); conn.close()
    start()
    recovered = request('/api/requests/'+crash_id)[2]
    check('actual_sigkill_restart_accounts_unknown_attempt', recovered['state']=='interrupted' and recovered['held']==0 and recovered['accounted']==304 and len(recovered['attempts'])==1)
    check('completed_receipt_unchanged_by_restart', request('/api/requests/'+healthy['id'])[2]==before)
    check('uncertain_operation_not_reexecuted', stream(project, 'slow', 'native_crash_001')[0]==409)
    workspace = request('/api/workspace')[2]
    receipts = {r['id']:request('/api/requests/'+r['id'])[2] for r in workspace['requests']}
    snapshot = {'workspace':workspace, 'receipts':receipts, 'default_request_id':fallback['id']}
    # No generated keys, session values or prompt bodies are part of this curated snapshot.
    serialized = json.dumps(snapshot)
    assert key not in serialized and rotated['key'] not in serialized and csrf not in serialized
    (OUT/'snapshot.json').write_text(json.dumps(snapshot, indent=2)+'\n')
    summary = {'status':'passed','provider':health['provider'],'checks':checks,
               'healthy_request_id':healthy['id'],'healthy_trace_id':healthy['trace_id'],
               'crash_request_id':crash_id,'protocol_fixture_used':False,
               'boundary':'Controlled synthetic local requests; observations are not latency benchmarks or customer production claims.'}
    (OUT/'verification.json').write_text(json.dumps(summary,indent=2)+'\n')
    print(json.dumps({'status':'passed','native_checks':len(checks),'receipt_count':len(receipts),'trace_id':healthy['trace_id']}))
finally:
    if proc is not None and proc.poll() is None:
        proc.terminate()
        try: proc.wait(timeout=10)
        except subprocess.TimeoutExpired: proc.kill(); proc.wait()
