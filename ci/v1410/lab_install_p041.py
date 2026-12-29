#!/usr/bin/env python3
from lab_api import *
admin,tenant=init()
catalog=api('GET','/api/v1/plugin/catalog',admin)
entries=[e for e in catalog if e.get('id')=='powerwall-local']
assert len(entries)==1
entry=entries[0]
fields=entry['fields']
for name,secret in [('POWERWALL_ALLOWED_CIDRS',False),('POWERWALL_GATEWAY_CA_B64',True)]:
    f=fields[name]; assert f['required'] is True and f['secret'] is secret and not f.get('default') and f.get('pattern')
assert entry['version']=='1.0.0' and not entry.get('installation')
row=api('POST','/api/v1/plugin/installs',admin,{'plugin_id':'powerwall-local','config':{}},headers={'Idempotency-Key':'tp819-lab-p041-install'})
assert row['state']=='pending_config' and row['generation']==0
path='/api/v1/plugin/installs/'+row['id']+'/config'
for config in ({'POWERWALL_ALLOWED_CIDRS':'0.0.0.0/0'},{'POWERWALL_ALLOWED_CIDRS':'::/0'},{'POWERWALL_GATEWAY_CA_B64':'invalid\nvalue'}):
    try: api('PUT',path,admin,{'config':config})
    except RuntimeError as exc: assert 'HTTP 400' in str(exc) or 'returned code 400' in str(exc)
    else: raise AssertionError('invalid operator input accepted')
    assert api('GET','/api/v1/plugin/installs/'+row['id'],admin)['state']=='pending_config'
ca=(ROOT.parent/'private'/'operator-ca.b64').read_text()
assert 0<len(ca)<=8192 and '\n' not in ca
row=api('PUT',path,admin,{'config':{'POWERWALL_ALLOWED_CIDRS':'172.31.219.240/32','POWERWALL_GATEWAY_CA_B64':ca}})
assert row['state'] in ('installing','enabled')
# Secret must not be in install API readback; compare only in private process.
assert ca not in json.dumps(row)
for _ in range(60):
    row=api('GET','/api/v1/plugin/installs/'+row['id'],admin)
    assert ca not in json.dumps(row)
    view={k:row.get(k) for k in ('id','plugin_id','state','desired','health','version','generation','op_step','error_code')}
    print('P041 install',view,flush=True)
    if row['state']=='enabled':
        assert row['version']=='1.0.0'
        save_private('p041-install-evidence.json',view);break
    if row['state'] in ('failed','disabled','error'):raise RuntimeError('P041 install failed')
    time.sleep(5)
else:raise RuntimeError('P041 install deadline')
