#!/usr/bin/env python3
"""Run only against an isolated seeded local PostgreSQL/API2 test instance."""
import json, os, secrets, subprocess, urllib.request, urllib.parse, urllib.error
BASE=os.environ.get('GEMSNOTE_API2_URL','http://127.0.0.1:19090').rstrip('/')
PG=os.environ.get('GEMSNOTE_TEST_PG_CONTAINER','')
assert os.environ.get('GEMSNOTE_DISPOSABLE_API2')=='1'
assert urllib.parse.urlsplit(BASE).hostname in ('127.0.0.1','localhost')
assert PG.startswith('gemsnote-api2-test-')
def sql(statement):
 return subprocess.check_output(['docker','exec',PG,'psql','-U','gemsnote_test','-d','gemsnote','-At','-v','ON_ERROR_STOP=1','-c',statement],text=True).strip()
def call(path,data=None,token=None,form=False):
 headers={}
 if token:headers['Authorization']='Bearer '+token
 if data is not None:
  headers['Content-Type']='application/x-www-form-urlencoded' if form else 'application/json'
  data=(urllib.parse.urlencode(data) if form else json.dumps(data)).encode()
 try:r=urllib.request.urlopen(urllib.request.Request(BASE+path,data,headers),timeout=15)
 except urllib.error.HTTPError as e:r=e
 with r:return r.status,json.load(r)
def api(path,data=None,token=None,form=False):
 status,result=call(path,data,token,form);assert status==200,(path,status,result);return result
admin=api('/api2/auth/login',{'email':'admin','pwd':'gemsnote'});at=admin['Token'];owner=admin['User']['UserId']
uid=secrets.token_hex(12)
# Test account only; no invitation or external mail is sent.
sql(f"INSERT INTO users(id,email,username,username_raw,pwd,verified,role) SELECT '{uid}','reader@example.test','reader','reader',pwd,true,'user' FROM users WHERE id='{owner}'")
assert api('/api2/web/adminResetPwd',{'userId':uid,'pwd':'reader-test-password'},at,True)['Ok']
rt=api('/api2/auth/login',{'email':'reader','pwd':'reader-test-password'})['Token']
book=api('/api2/bootstrap',token=at)['Notebooks'][0]['NotebookId']
target=secrets.token_hex(12)
assert api('/api2/notebook/addNotebook',{'notebookId':target,'title':'Reader shelf'},rt,True).get('NotebookId')==target
note=secrets.token_hex(12)
original=api('/api2/save',{'noteId':note,'notebookId':book,'title':'Shared original','content':'# original','isNew':True,'isMarkdown':True,'tags':'shared'},at)
share=api('/api2/share/addShareNote',{'noteId':note,'emails[0]':'reader@example.test','perm':0},at,True)
assert share['reader@example.test']['Ok'],share
# API2 accepts names (case-insensitive, trimmed) without changing response keys.
byname=api('/api2/share/addShareNote',{'noteId':note,'emails[0]':' Reader ','perm':1},at,True)
assert byname[' Reader ']['Ok'] and byname[' Reader ']['Id']==uid,byname
assert not api('/api2/share/addShareNote',{'noteId':note,'emails[0]':'ADMIN'},at,True)['ADMIN']['Ok']
assert not api('/api2/share/addShareNote',{'noteId':note,'emails[0]':admin['User']['Email']},at,True)[admin['User']['Email']]['Ok']
assert not api('/api2/share/addShareNote',{'noteId':note,'emails[0]':'missing-user'},at,True)['missing-user']['Ok']
assert not api('/api2/share/addShareNote',{'noteId':note,'emails[0]':'reader'},rt,True)['reader']['Ok']
suggestions=api('/api2/bootstrap',token=at)['Sharing']['Suggestions']
assert [u['Username'] for u in suggestions].count('reader')==1,suggestions
assert all('Email' not in u for u in suggestions)
assert not api('/api2/bootstrap',token=rt)['Sharing']['Suggestions']
sql(f"UPDATE users SET flag='D' WHERE id='{uid}'")
assert not api('/api2/share/addShareNote',{'noteId':note,'emails[0]':'reader'},at,True)['reader']['Ok']
assert all(u['UserId']!=uid for u in api('/api2/bootstrap',token=at)['Sharing']['Suggestions'])
sql(f"UPDATE users SET flag='A' WHERE id='{uid}'")

out=api('/api2/bootstrap',token=at)['Sharing']['Recipients']
assert any(u['UserId']==uid and u['Username']=='reader' and note in u['NoteIds'] for u in out),out
received=api('/api2/document',{'noteId':note},rt)
assert not received['Writable'] and received['Note']['IsShared']
# Stored historical placements must no longer mix received shares into owned books.
sql(f"INSERT INTO shared_note_placements(user_id,note_id,notebook_id) VALUES('{uid}','{note}','{target}') ON CONFLICT(user_id,note_id) DO UPDATE SET notebook_id=EXCLUDED.notebook_id")
assert call('/api2/shared/move',{'noteId':note,'notebookId':target},rt)[0]==403
placed=api('/api2/bootstrap',token=rt)['Sharing']
assert placed['Placements']=={} and placed['PlacedShares']==[]
assert api('/api2/document',{'noteId':note},rt)['Note']['NotebookId']==book
unchanged=api('/api2/document',{'noteId':note},at)
assert unchanged==original,(unchanged,original)
assert call('/api2/shared/move',{'noteId':note,'notebookId':book},rt)[0]==403
assert call('/api2/shared/move',{'noteId':note,'notebookId':target},at)[0]==403
assert call('/api2/shared/move',{'noteId':note,'notebookId':target})[0]==401
assert not api('/api2/save',{'noteId':note,'notebookId':target,'ownerId':owner,'usn':original['Note']['Usn'],'title':'overwrite','content':'bad','isMarkdown':True},rt).get('Writable',False)
copy=api('/api2/note/copySharedNote',{'noteIds[0]':note,'notebookId':target,'fromUserId':owner},rt,True)
assert copy['Ok'],copy
copyid=copy['Item'][0]['NoteId'];assert copyid!=note
copied=api('/api2/document',{'noteId':copyid},rt)
assert copied['Writable'] and copied['Note']['UserId']==uid and copied['Content']=='# original'
changed=api('/api2/save',{'noteId':copyid,'notebookId':target,'usn':copied['Note']['Usn'],'title':'Independent','content':'# editable copy','isMarkdown':True},rt)
assert changed['Content']=='# editable copy'
assert api('/api2/document',{'noteId':note},at)==original
snapshot=api('/api2/shared/snapshots',{},rt)
assert snapshot['Sharing']['Placements']=={}
assert api('/api2/share/deleteShareNote',{'noteId':note,'toUserId':uid},at,True)
assert not api('/api2/bootstrap',token=rt)['Sharing']['PlacedShares']
assert any(u['UserId']==uid for u in api('/api2/bootstrap',token=at)['Sharing']['Suggestions'])
assert not api('/api2/bootstrap',token=at)['Sharing']['Recipients']
assert call('/api2/document',{'noteId':note},rt)[0]==403
assert call('/api2/shared/move',{'noteId':note,'notebookId':target},rt)[0]==403
assert api('/api2/document',{'noteId':copyid},rt)['Content']=='# editable copy'
# Inherited notebook and group shares must contribute effective recipients too.
group=secrets.token_hex(12)
sql(f"INSERT INTO groups(id,user_id,title) VALUES('{group}','{owner}','Readers'); INSERT INTO group_users(id,group_id,user_id) VALUES('{secrets.token_hex(12)}','{group}','{uid}'); INSERT INTO share_notebooks(id,user_id,to_group_id,notebook_id) VALUES('{secrets.token_hex(12)}','{owner}','{group}','{book}')")
assert any(note in u['NoteIds'] for u in api('/api2/bootstrap',token=at)['Sharing']['Recipients'])
assert api('/api2/document',{'noteId':note},rt)['Writable'] is False
print('PASS username/email sharing, shared navigation, legacy placements ignored, owner isolation, independent copy, revocation, group/notebook grants')
