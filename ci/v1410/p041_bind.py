#!/usr/bin/env python3
from lab_api import *
from hashlib import sha256
admin,tenant=init()
other=second_tenant(admin)
state={}
endpoint='https://172.31.219.240:8443'
configs={
    'A':{'endpoint':endpoint,'site_id':'fixture-site-a','email':'a@example.invalid','password':'fixture-approved-a','interval_seconds':15},
    'B':{'endpoint':endpoint,'site_id':'fixture-site-b','email':'b@example.invalid','password':'fixture-approved-b','interval_seconds':15},
}
tokens={'A':tenant,'B':other}
tasks=[('GRID','A','grid',{'power':-500}),('PV','A','pv',{'power':2500,'energy':12.345}),('BATTERY','A','battery',{'power':-900,'soc':67.5}),('ZERO','B','grid',{'power':0})]
access={}
for group,config in configs.items():
    token=tokens[group]
    p=api('GET','/api/v1/service/plugin/info',token,query={'service_identifier':'powerwall-local'})
    assert p['id']
    form=api('GET','/api/v1/service/access/voucher/form',token,query={'service_plugin_id':p['id']})
    assert all(field in json.dumps(form) for field in ('site_id','endpoint','email','password')) and 'ca_pem' not in json.dumps(form) and 'ca_b64' not in json.dumps(form)
    voucher=json.dumps(config,separators=(',',':'))
    assert len(voucher.encode())<999
    row=api('POST','/api/v1/service/access',token,{'name':'TP819-LAB-P041-'+group,'service_plugin_id':p['id'],'voucher':voucher},headers={'Idempotency-Key':'tp819-lab-p041-'+group})
    assert row['id']
    result=api('GET','/api/v1/service/access/device/list',token,query={'voucher':voucher,'page':1,'page_size':10})
    assert len(result['list'])==3
    access[group]=(row['id'],voucher,result['list'])
for task,group,role,expected in tasks:
    token=tokens[group];access_id,voucher,records=access[group]
    remote=configs[group]['site_id']+'/'+role
    device_number='pw-'+sha256((endpoint.lower()+'\x00'+remote).encode()).hexdigest()[:24]
    devices=[r for r in records if r.get('device_number')==device_number];assert len(devices)==1
    d=devices[0];ident=json.loads(d['protocol_config'])
    assert ident=={'remote_id':remote,'device_number':device_number}
    name='TP819-LAB-P041-'+task
    t=api('POST','/api/v1/device/template',token,{'name':name,'description':'Disposable synthetic monitoring model; not a resource-center publication'})
    if isinstance(t,dict) and t.get('id'):tid=t['id']
    else:
        rows=api('GET','/api/v1/device/template',token,query={'name':name,'page':1,'page_size':10})
        hits=[x for x in rows['list'] if x.get('name')==name];assert len(hits)==1;tid=hits[0]['id']
    for key in expected:
        unit={'power':'W','energy':'kWh','soc':'%'}[key]
        api('POST','/api/v1/device/model/telemetry',token,{'data_identifier':key,'data_name':key,'unit':unit,'data_type':'Number','read_write_flag':'R','description':'Synthetic fixture','device_template_id':tid})
    new=api('POST','/api/v1/device_config',token,{'name':name+'-config','device_type':'1','protocol_type':'MQTT','device_conn_type':'B','device_template_id':tid})
    result=api('POST','/api/v1/device/service/access/batch',token,{'service_access_id':access_id,'device_list':[{'device_name':name,'device_number':device_number,'device_config_id':new['id'],'protocol_config':d['protocol_config']}]})
    if isinstance(result,list) and len(result)==1:bound=result[0]
    else:
        rows=api('GET','/api/v1/device/list',token,query={'name':name,'page':1,'page_size':10});hits=[r for r in rows['list'] if r.get('name')==name];assert len(hits)==1;bound=hits[0]
    state[task]={'device_id':bound['id'],'group':group,'device_number':device_number,'voucher':voucher,'expected':expected,'access_id':access_id}
    save_private('p041-bound-ids.json',state)
assert len({x['device_id'] for x in state.values()})==4
