#!/usr/bin/env python3
from lab_api import *
import hashlib
admin,tenant=init()
installation=next(e['installation'] for e in api('GET','/api/v1/plugin/catalog',admin) if e['id']=='discovergy-cloud')
assert installation['state']=='enabled'
plugin=api('GET','/api/v1/service/plugin/info',tenant,query={'service_identifier':'discovergy-cloud'})
pid=plugin['id']
form=api('GET','/api/v1/service/access/voucher/form',tenant,query={'service_plugin_id':pid})
assert 'meter_id' in json.dumps(form) and 'password' in json.dumps(form)
state={}
for task,usage,watts in [('GRID','grid',-123),('PV','pv',200)]:
    number='inexogy-'+hashlib.sha256(('meter-'+usage+'\0'+usage).encode()).hexdigest()[:32]
    name='TP819-LAB-P009-'+task
    voucher=json.dumps({'meter_id':'meter-'+usage,'usage':usage,'user':usage+'@fixture.invalid','password':'fixture-password','interval_seconds':30,'timeout_seconds':8})
    aid=api('POST','/api/v1/service/access',tenant,{'name':name,'service_plugin_id':pid,'voucher':voucher})['id']
    records=api('GET','/api/v1/service/access/device/list',tenant,query={'voucher':voucher,'page':1,'page_size':10})['list']
    assert len(records)==1
    d=records[0];pc=json.loads(d['protocol_config'])
    assert d['device_number']==number==pc['device_number'] and pc['remote_id']==number and not d.get('is_bind',False)
    template=api('POST','/api/v1/device/template',tenant,{'name':name,'description':'synthetic read-only inexogy test'})
    if isinstance(template,dict) and template.get('id'):
        tid=template['id']
    else:
        hits=[x for x in api('GET','/api/v1/device/template',tenant,query={'name':name,'page':1,'page_size':10})['list'] if x.get('name')==name]
        assert len(hits)==1
        tid=hits[0]['id']
    for k,u,typ in [(usage+'_power_w','W','Number'),('import_energy_kwh','kWh','Number'),('export_energy_kwh','kWh','Number')]:
        api('POST','/api/v1/device/model/telemetry',tenant,{'data_identifier':k,'data_name':k,'unit':u,'data_type':typ,'read_write_flag':'R','description':'Synthetic fixture field','device_template_id':tid})
    cid=api('POST','/api/v1/device_config',tenant,{'name':name+'-config','device_type':'1','protocol_type':'MQTT','device_conn_type':'B','device_template_id':tid})['id']
    result=api('POST','/api/v1/device/service/access/batch',tenant,{'service_access_id':aid,'device_list':[{'device_name':name,'device_number':number,'device_config_id':cid,'protocol_config':d['protocol_config']}]})
    if isinstance(result,list) and len(result)==1:
        bound=result[0]
    else:
        hits=[r for r in api('GET','/api/v1/device/list',tenant,query={'name':name,'page':1,'page_size':10})['list'] if r.get('name')==name]
        assert len(hits)==1
        bound=hits[0]
    state[task]={'device_id':bound['id'],'device_number':number,'voucher':voucher,'expected':{usage+'_power_w':watts,'import_energy_kwh':.2,'export_energy_kwh':.1},'recovery':{usage+'_power_w':0,'import_energy_kwh':.3,'export_energy_kwh':.15}}
    save_private('p009-bound-ids.json',state)
assert state['GRID']['device_id']!=state['PV']['device_id']
print('BIND COMPLETE')
