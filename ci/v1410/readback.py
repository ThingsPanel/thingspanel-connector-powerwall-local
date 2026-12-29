#!/usr/bin/env python3
from lab_api import *
from math import isclose
import subprocess
admin,tenant=init()
other=second_tenant(admin)
tokens={'A':tenant,'B':other}
state=read_private('p041-bound-ids.json')
assert set(state)=={'GRID','PV','BATTERY','ZERO'}
def token(info):return tokens[info['group']]
def wait_for(label,fn,seconds=180):
    end=time.monotonic()+seconds
    while time.monotonic()<end:
        try:
            if fn():print('PASS',label,flush=True);return
        except (RuntimeError,TimeoutError,urllib.error.URLError):pass
        time.sleep(5)
    print('FAIL_GATE',label,flush=True);raise RuntimeError('timed out '+label)
def eq(v,w):return not isinstance(v,bool) and isinstance(v,(float,int)) and isclose(v,w,rel_tol=0,abs_tol=1e-8)
def discovered(i,bound):
    d=api('GET','/api/v1/service/access/device/list',token(i),query={'voucher':i['voucher'],'page':1,'page_size':10})
    return any(r['device_number']==i['device_number'] and r.get('is_bind',False)==bound for r in d['list'])
def current(i):
    d=api('GET','/api/v1/telemetry/datas/current/'+i['device_id'],token(i))
    return isinstance(d,list) and all(any(r.get('device_id')==i['device_id'] and r.get('key')==k and r.get('ts') is not None and eq(r.get('value'),v) for r in d) for k,v in i['expected'].items())
def history(i):
    now=int(time.time())
    for k,v in i['expected'].items():
        rows=api('GET','/api/v1/telemetry/datas/history',token(i),query={'device_id':i['device_id'],'key':k,'start_time':now-600,'end_time':now+2})
        if not isinstance(rows,list) or not any(r.get('device_id')==i['device_id'] and r.get('key')==k and r.get('ts') is not None and eq(r.get('value'),v) for r in rows):return False
    return True
def status(i,expected):
    s=api('GET','/api/v1/device/online/status/'+i['device_id'],token(i))
    return s.get('is_online')==expected
for task,i in state.items():
    wait_for(task+' bound device discovery',lambda:discovered(i,True))
    wait_for(task+' exact current values through tenant API',lambda:current(i))
    wait_for(task+' exact history data through tenant API',lambda:history(i))
    wait_for(task+' online through tenant API',lambda:status(i,1))
# Independent tenant cannot obtain the other tenant's telemetry by known ID.
for i in state.values():
    try:
        got=api('GET','/api/v1/telemetry/datas/current/'+i['device_id'],tokens['B' if i['group']=='A' else 'A'])
    except RuntimeError as exc:
        assert 'code 201001' in str(exc) or 'HTTP 403' in str(exc)
    else:raise AssertionError('foreign read did not return stock permission denial')
print('PASS cross-tenant telemetry denied')
# Fixture-only mode switch; private runner-owned file, container mounts read-only.
mode=ROOT.parent/'private/tls-fixture/mode'
mode.chmod(0o644);mode.write_text('deny-a');mode.chmod(0o444)
for task in ('GRID','PV','BATTERY'):
    wait_for(task+' terminal authorization denial and offline',lambda:status(state[task],0))
wait_for('ZERO isolated unaffected customer remains online',lambda:status(state['ZERO'],1) and current(state['ZERO']))
# No automatic re-login after terminal explicit 403. Logs contain fixed fixture
# category lines only and are not included in artifact.
def login_count():
    raw=subprocess.check_output(['docker','logs',os.environ['TP819_PROJECT']+'-simulator'],stderr=subprocess.STDOUT,text=True,timeout=10)
    return raw.splitlines().count('LOGIN_A')
before=login_count();time.sleep(35);assert login_count()==before
print('PASS terminal authorization stops fixture login retry')
# Restore only by an explicitly new ordinary authorized fixture credential,
# regular tenant access update, and normal managed reconciliation.
mode.chmod(0o644);mode.write_text('recovered-a');mode.chmod(0o444)
new=json.loads(state['GRID']['voucher']);new['password']='fixture-approved-a2'
voucher=json.dumps(new,separators=(',',':'))
assert len(voucher.encode())<999
api('PUT','/api/v1/service/access',tenant,{'id':state['GRID']['access_id'],'voucher':voucher})
for task in ('GRID','PV','BATTERY'):
    state[task]['voucher']=voucher
    wait_for(task+' updated credential recovery',lambda:status(state[task],1) and current(state[task]))
assert login_count()>before
print('PASS normal tenant credential update recovers rejected connection')
for task,i in state.items():
    api('DELETE','/api/v1/device/'+i['device_id'],token(i))
    wait_for(task+' unbound device discovery',lambda:discovered(i,False),90)
