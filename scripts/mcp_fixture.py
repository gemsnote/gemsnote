"""Loopback-only, synthetic MCP fixture for the owned Revel HTTP test stack.

No provider credentials, external accounts or business operations are used.
"""
import http.server
import http.client
import json
import secrets
import threading
import urllib.parse


class MCPFixture:
    def __init__(self):
        self.calls = []
        self.started=threading.Event()
        self.release=threading.Event()
        fixture = self

        class Handler(http.server.BaseHTTPRequestHandler):
            def log_message(self, *_args):
                pass

            def do_GET(self):
                self.send_error(405)

            def do_POST(self):
                identity = self.headers.get("Authorization", "").removeprefix("Bearer ") or self.headers.get("X-API-Key","")
                if identity not in ("", "fixture-public", "fixture-alice", "fixture-bob"):
                    self.send_error(401)
                    return
                if self.headers.get("Cookie"):
                    self.send_error(400)
                    return
                data = json.loads(self.rfile.read(int(self.headers.get("Content-Length", 0))))
                method = data["method"]
                if "id" not in data:
                    self.send_response(202)
                    self.end_headers()
                    return
                if method == "initialize":
                    result = {"protocolVersion": "2025-11-25", "capabilities": {"tools": {}}, "serverInfo": {"name": "isolated-fixture", "version": "1"}}
                elif method == "tools/list":
                    result = {"tools": [{"name": "echo", "description": "Synthetic fixture echo", "inputSchema": {"type": "object", "required": ["text"], "additionalProperties": False, "properties": {"text": {"type": "string"}}}, "annotations": {"readOnlyHint": True}}]}
                elif method == "tools/call":
                    fixture.calls.append(identity)
                    if data.get("params",{}).get("arguments",{}).get("text")=="wait-cancel":
                        fixture.started.set();fixture.release.wait(timeout=15)
                    result = {"content": [{"type": "text", "text": "synthetic response " + str(len(fixture.calls))}], "isError": False}
                else:
                    result = {}
                raw = json.dumps({"jsonrpc": "2.0", "id": data["id"], "result": result}).encode()
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(raw)))
                self.end_headers()
                try:self.wfile.write(raw)
                except (BrokenPipeError,ConnectionResetError):pass

        self.server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        self.server.daemon_threads = True
        self.thread = threading.Thread(target=self.server.serve_forever, daemon=True)
        self.thread.start()
        self.origin = f"http://127.0.0.1:{self.server.server_port}"

    def close(self):
        self.server.shutdown()
        self.server.server_close()
        self.thread.join(timeout=5)


def run_mcp_checks(api, request, admin, other, fixture,base,keep_live=False):
    raw_api=api
    def api(path,body=None,token="",method=None,**kwargs):
        if body and body.get("enabled") and path.startswith("/api2/admin/mcp/services") and (path=="/api2/admin/mcp/services" or method=="PATCH"):
            preview={**body}
            if body.get("mode")=="personal":preview["previewCredential"]="fixture-alice"
            checked=raw_api("/api2/admin/mcp/services/preview",preview,token)
            body={**body,"testToken":checked["TestToken"]}
        return raw_api(path,body,token,method,**kwargs)
    assert request("/api2/admin/mcp/services/preview",{},token=other)[0]==403
    assert request("/api2/admin/mcp/services/preview",{})[0]==401
    assert request("/api2/admin/mcp/registry/search",{"queries":[]},token=admin)[0]==400

    assert api("/api2/bootstrap", token=admin)["MCP"]["Configured"]
    assert request("/api2/admin/mcp/services")[0] == 401
    assert request("/api2/admin/mcp/services", token=other)[0] == 403
    assert request("/api2/mcp/services?token=" + admin)[0] == 401
    assert request("/api2/admin/mcp/services", {"name": "form"}, token=admin, form=True)[0] == 400
    assert request("/api2/mcp/tools", {"userId": "forged-account"}, token=admin)[0] == 400
    assert request("/api2/mcp/tools", {"query": "x"*(1024*1024+1)},token=admin)[0]==413
    parsed=urllib.parse.urlsplit(base)
    conn=http.client.HTTPConnection(parsed.hostname,parsed.port,timeout=10)
    try:
        parts=iter([b'{"query":"']+[b'x'*65536]*17+[b'"}'])
        conn.request('POST','/api2/mcp/tools',body=parts,headers={'Content-Type':'application/json','Authorization':'Bearer '+admin},encode_chunked=True)
        response=conn.getresponse()
        assert response.status==413 and json.loads(response.read())=={'Ok':False,'Msg':'mcpLimitExceeded'},'chunked request bypassed MCP input bound'
    finally:conn.close()
    assert api("/api2/admin/mcp/services",token=admin)["Services"]==[]
    # No MCP feature switch or public origin allowlist is configured. Only an
    # administrator may register public HTTPS endpoints; saving makes no call.
    public_input={"name":"Public HTTPS without allowlist","mode":"public","auth":"none","endpoint":"https://mcp.example/mcp","enabled":False}
    assert request("/api2/admin/mcp/services",public_input,token=other)[0]==403
    assert request("/api2/admin/mcp/services",{**public_input,"enabled":True},token=admin)[0]==409
    unrestricted=api("/api2/admin/mcp/services",public_input,token=admin)["Service"]
    patch={**unrestricted,"endpoint":"https://another.example:8443/mcp"}
    assert request(f"/api2/admin/mcp/services/{unrestricted['id']}",patch,method="PATCH",token=other)[0]==403
    unrestricted=api(f"/api2/admin/mcp/services/{unrestricted['id']}",patch,method="PATCH",token=admin)["Service"]
    api(f"/api2/admin/mcp/services/{unrestricted['id']}",{"version":unrestricted["version"]},method="DELETE",token=admin)
    for endpoint in ("file:///etc/passwd","https://mcp.example/mcp?token=secret","https://secret@mcp.example/mcp"):
        assert request("/api2/admin/mcp/services",{**public_input,"endpoint":endpoint},token=admin)[0]==400
    assert fixture.calls==[],"saving a public address executed a remote tool"
    public = api("/api2/admin/mcp/services", {"name": "Fixture public", "mode": "public", "auth": "bearer", "endpoint": fixture.origin, "credential": "fixture-public", "enabled": True}, token=admin)["Service"]
    service = public["id"]
    assert "credential" not in public
    public = api(f"/api2/admin/mcp/services/{service}", {**public,"timeoutSeconds":5,"concurrency":1,"dailyCalls":100}, method="PATCH",token=admin)["Service"]
    assert public["timeoutSeconds"]==5 and public["concurrency"]==1 and public["dailyCalls"]==100 and public["lastCheckStatus"]=="connected"
    discovered = api(f"/api2/admin/mcp/services/{service}/test", {"version": public["version"]}, token=admin)["Tools"]
    assert len(discovered) == 1 and discovered[0]["risk"] == "unknown"
    checked=api(f"/api2/admin/mcp/services/{service}/tools", token=admin)["Service"]
    assert checked["lastCheckStatus"]=="connected" and checked["lastCheckedAt"]
    assert fixture.calls == [], "connection test executed a business tool"
    for token in (admin, other):
        api(f"/api2/mcp/services/{service}/connection", {"version": public["version"], "enabled": True}, method="PUT", token=token)
    assert api("/api2/mcp/tools", {"serviceIds": [service]}, token=admin)["Tools"] == []
    public = api(f"/api2/admin/mcp/services/{service}/tools", {"version": public["version"], "policies": [{"name": "echo", "allowed": True, "risk": "read", "schemaDigest": discovered[0]["schemaDigest"]}]}, method="PUT", token=admin)["Service"]
    tools = api("/api2/mcp/tools", {"serviceIds": [service]}, token=other)["Tools"]
    call = {"id": secrets.token_hex(12), "serviceId": service, "tool": "echo", "revision": tools[0]["revision"], "arguments": {"text": "synthetic"}}
    result = api("/api2/mcp/calls", call, token=other)["Call"]
    assert result["status"] == "completed" and result["result"]["text"].startswith("synthetic response")
    api("/api2/mcp/calls", call, token=other)
    assert fixture.calls == ["fixture-public"], "duplicate call replayed"
    assert api(f"/api2/mcp/calls/{call['id']}",token=other)["Call"]==result
    assert request(f"/api2/mcp/calls/{call['id']}", token=admin)[0] == 404
    assert request("/api2/mcp/calls", {**call, "arguments": {"text": "changed"}}, token=other)[0] == 409
    assert request("/api2/mcp/calls", {**call, "id": secrets.token_hex(12), "arguments": {"text": 1}}, token=other)[0] == 400

    personal = api("/api2/admin/mcp/services", {"name": "Fixture personal", "mode": "personal", "auth": "bearer", "endpoint": fixture.origin, "enabled": True, "credentialLabel": "Fixture token"}, token=admin)["Service"]
    pid = personal["id"]
    test = api(f"/api2/admin/mcp/services/{pid}/test", {"version": personal["version"]}, token=admin)
    assert test["Authenticated"] is False, "personal authentication claimed without credentials"
    assert api(f"/api2/admin/mcp/services/{pid}/tools",token=admin)["Service"]["lastCheckStatus"]=="connected"
    personal=api(f"/api2/admin/mcp/services/{pid}/tools",{"version":personal["version"],"policies":[{"name":"*","allowed":False,"risk":"unknown","schemaDigest":""},{"name":"echo","allowed":True,"risk":"unknown","schemaDigest":""}]},method="PUT",token=admin)["Service"]
    for token, credential in ((admin, "fixture-alice"), (other, "fixture-bob")):
        api(f"/api2/mcp/services/{pid}/connection", {"version": personal["version"], "enabled": True, "credential": credential}, method="PUT", token=token)
    assert request(f"/api2/mcp/services/{pid}/connection", {"version": personal["version"], "enabled": True, "credential": "invalid-fixture-token"}, method="PUT", token=other)[0] == 502
    for token, credential in ((admin, "fixture-alice"), (other, "fixture-bob")):
        tools = api("/api2/mcp/tools", {"serviceIds": [pid]}, token=token)["Tools"]
        assert tools[0]["risk"] == "unknown", "remote readOnlyHint granted automatic authority"
        api("/api2/mcp/calls", {"id": secrets.token_hex(12), "serviceId": pid, "tool": "echo", "revision": tools[0]["revision"], "arguments": {"text": "synthetic"}}, token=token)
        assert fixture.calls[-1] == credential
        data = api("/api2/mcp/services", token=token)
        assert not any(secret in json.dumps(data) for secret in ("fixture-alice", "fixture-bob", "fixture-public"))
        assert all("endpoint" not in c["service"] for c in data["Services"])
    api(f"/api2/mcp/services/{pid}/credential", method="DELETE", token=other)
    assert request("/api2/mcp/tools", {"serviceIds": [pid]}, token=other)[0] == 403
    quota=api("/api2/admin/mcp/services",{"name":"Fixture quota","mode":"personal","auth":"bearer","endpoint":fixture.origin,"enabled":True,"dailyCalls":1},token=admin)["Service"]
    api(f"/api2/admin/mcp/services/{quota['id']}/test",{"version":quota["version"]},token=admin)
    assert request(f"/api2/mcp/services/{quota['id']}/connection",{"version":quota["version"],"enabled":True,"credential":"fixture-alice"},method="PUT",token=admin)[0]==429
    api(f"/api2/admin/mcp/services/{quota['id']}",{"version":quota["version"]},method="DELETE",token=admin)
    tools=api("/api2/mcp/tools",{"serviceIds":[service]},token=admin)["Tools"]
    waiting={"id":secrets.token_hex(12),"serviceId":service,"tool":"echo","revision":tools[0]["revision"],"arguments":{"text":"wait-cancel"}}
    finished=[]
    def invoke():
        try:finished.append(api("/api2/mcp/calls",waiting,token=admin))
        except Exception as error:finished.append(error)
    pending=threading.Thread(target=invoke,daemon=True);pending.start()
    assert fixture.started.wait(timeout=5),"MCP pending call did not reach the fixture"
    assert api(f"/api2/mcp/calls/{waiting['id']}/cancel",method="POST",token=admin)["Status"]=="stopRequested"
    pending.join(timeout=5);fixture.release.set()
    assert not pending.is_alive() and finished and isinstance(finished[0],dict),finished
    assert finished[0]["Call"]["status"]=="unknown"
    for auth in ("none","header"):
        payload={"name":"Fixture "+auth,"mode":"public","auth":auth,"endpoint":fixture.origin,"enabled":True}
        if auth=="header":payload.update({"header":"X-API-Key","credential":"fixture-public"})
        definition=api("/api2/admin/mcp/services",payload,token=admin)["Service"]
        tool=api(f"/api2/admin/mcp/services/{definition['id']}/test",{"version":definition["version"]},token=admin)["Tools"][0]
        definition=api(f"/api2/admin/mcp/services/{definition['id']}/tools",{"version":definition["version"],"policies":[{"name":"echo","allowed":True,"risk":"unknown","schemaDigest":tool["schemaDigest"]}]},method="PUT",token=admin)["Service"]
        api(f"/api2/mcp/services/{definition['id']}/connection",{"version":definition["version"],"enabled":True},method="PUT",token=admin)
        tool=api("/api2/mcp/tools",{"serviceIds":[definition["id"]]},token=admin)["Tools"][0]
        api("/api2/mcp/calls",{"id":secrets.token_hex(12),"serviceId":definition["id"],"tool":"echo","revision":tool["revision"],"arguments":{"text":"fixture"}},token=admin)
        assert fixture.calls[-1]==("" if auth=="none" else "fixture-public"),"wrong MCP authorization header"
        api(f"/api2/admin/mcp/services/{definition['id']}",{"version":definition["version"]},method="DELETE",token=admin)
    api(f"/api2/admin/mcp/services/{service}", {"version": public["version"]}, method="DELETE", token=admin)
    api(f"/api2/admin/mcp/services/{pid}", {"version": personal["version"]}, method="DELETE", token=admin)
    print("MCP real API2: admin role, JSON PUT/PATCH/DELETE, public approval, personal isolation, atomic credential update, idempotency and fixed-endpoint transport passed", flush=True)
    if keep_live:
        definition=api('/api2/admin/mcp/services',{'name':'MCP Browser live','mode':'public','auth':'bearer','credential':'fixture-public','endpoint':fixture.origin,'enabled':True},token=admin)['Service']
        tool=api(f"/api2/admin/mcp/services/{definition['id']}/test",{'version':definition['version']},token=admin)['Tools'][0]
        definition=api(f"/api2/admin/mcp/services/{definition['id']}/tools",{'version':definition['version'],'policies':[{'name':'echo','allowed':True,'risk':'write','schemaDigest':tool['schemaDigest']}]},method='PUT',token=admin)['Service']
        api(f"/api2/mcp/services/{definition['id']}/connection",{'version':definition['version'],'enabled':True},method='PUT',token=admin)
        return definition['id']
