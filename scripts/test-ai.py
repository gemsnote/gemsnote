#!/usr/bin/env python3
"""Build and exercise the real Revel API with disposable PG/Redis/model only.

Run GEMSNOTE_AI_E2E=1 python3 scripts/test-ai.py. No provider key or existing
database is accepted. Every process, container and runtime directory is owned
by this invocation; application files and live accounts are never modified.
"""
import base64
import contextlib
import hashlib
import http.server
import json
import os
from pathlib import Path
import re
import secrets
import signal
import shutil
import socket
import subprocess
import sys
# Local test modules must not leave bytecode in the worktree.
sys.dont_write_bytecode = True
import tempfile
import threading
import time
import urllib.error
import urllib.parse
import urllib.request


def main():
    if os.environ.get("GEMSNOTE_AI_E2E") != "1":
        raise SystemExit("Set GEMSNOTE_AI_E2E=1 to run isolated local fixtures")
    root = Path(__file__).resolve().parents[1]
    image = os.environ.get("GEMSNOTE_AI_TEST_IMAGE", "")
    api_style = os.environ.get("GEMSNOTE_AI_TEST_API_STYLE", "openai-chat")
    if api_style not in ("openai-chat", "anthropic-messages"):
        raise SystemExit("Unsupported fixture AI protocol")
    reasoning = os.environ.get("GEMSNOTE_AI_TEST_REASONING", "default" if api_style == "openai-chat" else "off")
    allowed = ("default", "none", "low", "medium", "high", "xhigh") if api_style == "openai-chat" else ("off", "default", "low", "medium", "high", "xhigh", "max")
    if reasoning not in allowed:
        raise SystemExit("Unsupported fixture reasoning mode")
    model_id = ("gpt-5.4" if reasoning != "default" else "fixture") if api_style == "openai-chat" else ("claude-sonnet-5" if reasoning != "off" else "fixture")
    adaptive = api_style == "anthropic-messages" and reasoning != "off"
    private_marker = "PRIVATE_NATIVE_THINKING_FIXTURE"
    go_race_test = os.environ.get("GEMSNOTE_AI_TEST_GO_RACE") == "1"
    fault_test = os.environ.get("GEMSNOTE_AI_TEST_FAULTS") == "1"
    browser_test = os.environ.get("GEMSNOTE_AI_TEST_BROWSER") == "1"
    native_test = os.environ.get("GEMSNOTE_AI_TEST_DESKTOP_NATIVE") == "1"
    desktop_test = os.environ.get("GEMSNOTE_AI_TEST_DESKTOP_LIVE") == "1"
    desktop_browser = os.environ.get("GEMSNOTE_AI_TEST_DESKTOP_BROWSER") == "1"
    mobile_test = os.environ.get("GEMSNOTE_AI_TEST_MOBILE_LIVE") == "1"
    flutter = os.environ.get("GEMSNOTE_FLUTTER_BIN") or shutil.which("flutter")
    if mobile_test and (not flutter or not shutil.which(flutter) or not (root / "mobile-app/test/live/ai_agent_test.dart").is_file()):
        raise SystemExit("Mobile live validation requires the matching Flutter worktree and Flutter on PATH (or GEMSNOTE_FLUTTER_BIN)")
    if desktop_browser and not desktop_test:
        raise SystemExit("Desktop browser validation also requires GEMSNOTE_AI_TEST_DESKTOP_LIVE=1")
    if desktop_test and not (root / "desktop-app/webapi/ai_live_test.go").is_file():
        raise SystemExit("Check out the matching Desktop implementation beside the shared frontend before running its live tests")
    contract = mcp_contract = None
    mcp_covered=set()
    if os.environ.get("GEMSNOTE_AI_TEST_SCHEMA") == "1" or os.environ.get("GEMSNOTE_MCP_E2E") == "1":
        import yaml
        from jsonschema import Draft7Validator
        # OpenAPI 3.0 nullable is converted to its JSON Schema equivalent.
        # Local refs stay intact, so the real responses exercise nested DTOs.
        def json_schema(value):
            if isinstance(value, list):
                return [json_schema(item) for item in value]
            if not isinstance(value, dict):
                return value
            result = {key: json_schema(item) for key, item in value.items() if key != "nullable"}
            if value.get("nullable") and isinstance(result.get("type"), str):
                result["type"] = [result["type"], "null"]
            return result
        # One merged API2 contract covers the AI and MCP paths checked here.
        merged = json_schema(yaml.safe_load((root / "docs/development/API2_OPENAPI.yaml").read_text()))
        if os.environ.get("GEMSNOTE_AI_TEST_SCHEMA") == "1":
            contract = merged
        if os.environ.get("GEMSNOTE_MCP_E2E") == "1":
            mcp_contract = merged
    server_user = os.environ.get("GEMSNOTE_AI_TEST_SERVER_USER", "")
    if image and sys.platform != "linux":
        raise SystemExit("Image fixture currently requires Linux host networking")
    if server_user and (not image or not re.fullmatch(r"[0-9]+:[0-9]+", server_user)):
        raise SystemExit("Non-root fixture requires an image and numeric UID:GID")
    containers, processes, logs = [], [], []
    image_roles = {}
    process_containers = {}
    gate = threading.Event()
    captured = []
    fixture_state = {}
    shared_files = {}

    class Model(http.server.BaseHTTPRequestHandler):
        def log_message(self, *args):
            pass

        def do_POST(self):
            native = self.path == "/v1/messages"
            if self.path not in ("/v1/chat/completions", "/v1/messages"):
                self.send_error(404)
                return
            if native:
                assert self.headers.get("x-api-key") == "fixture-model-key" and self.headers.get("anthropic-version") == "2026-10-21"
                assert not self.headers.get("Authorization") and not self.headers.get("Cookie")
            else:
                assert self.headers.get("Authorization") == "Bearer fixture-model-key"
            body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
            is_handoff = body.get("model") == "handoff-fixture"
            native_adaptive = adaptive and not is_handoff

            if native:
                assert body["thinking"] == ({"type": "adaptive", "display": "omitted"} if native_adaptive else {"type": "disabled"})
                assert "store" not in body and "max_completion_tokens" not in body
                if native_adaptive and reasoning != "default":
                    assert body["output_config"] == {"effort": reasoning}
                else:
                    assert "output_config" not in body
                neutral = []
                if body.get("system"):
                    neutral.append({"role": "system", "content": body["system"]})
                for message in body["messages"]:
                    uses = [b for b in message["content"] if b["type"] == "tool_use"]
                    hidden = [b for b in message["content"] if b["type"] in ("thinking", "redacted_thinking")]
                    if native_adaptive and uses:
                        assert hidden == [
                            {"type": "thinking", "thinking": private_marker + " 😀\r\n", "signature": "opaque-signature:" + uses[0]["id"], "native_extra": "preserve"},
                            {"type": "redacted_thinking", "data": "opaque-redacted:" + uses[0]["id"]},
                        ], "native thinking/signatures did not survive the tool round"
                    elif hidden:
                        raise AssertionError("private state outside adaptive assistant tool round")
                    for block in message["content"]:
                        if block["type"] == "text":
                            neutral.append({"role": message["role"], "content": block["text"]})
                        elif block["type"] == "tool_use":
                            neutral.append({"role": "assistant", "content": "", "tool_calls": [{"id": block["id"], "type": "function", "function": {"name": block["name"], "arguments": json.dumps(block["input"])}}]})
                        elif block["type"] == "tool_result":
                            neutral.append({"role": "tool", "tool_call_id": block["tool_use_id"], "content": block["content"]})
                        elif block["type"] in ("thinking", "redacted_thinking"):
                            assert native_adaptive
                        else:
                            raise AssertionError("unexpected native request block")
                body = {**body, "messages": neutral, "tools": [{"type": "function", "function": {"name": tool["name"], "parameters": tool["input_schema"]}} for tool in body.get("tools", [])]}
            assert body["model"] == ("handoff-fixture" if is_handoff else model_id)
            if not native:
                if is_handoff or reasoning == "default":
                    assert "reasoning_effort" not in body
                else:
                    assert body["reasoning_effort"] == reasoning
            captured.append(body)
            if native and any(m.get('role') == 'user' and m.get('content') == 'Protocol continuity fixture' for m in body['messages']):
                call_id = 'fixture-call-' + str(sum(m.get('role') == 'tool' for m in body['messages']))
                blocks = [
                    {'type': 'thinking', 'thinking': private_marker + ' 😀\r\n', 'signature': 'opaque-signature:' + call_id, 'native_extra': 'preserve'},
                    {'type': 'redacted_thinking', 'data': 'opaque-redacted:' + call_id},
                    {'type': 'tool_use', 'id': call_id, 'name': 'propose_note_updates', 'input': {'title': 'Synthetic only'}},
                ]
                self.send_response(200); self.send_header('Content-Type', 'application/json'); self.end_headers()
                self.wfile.write(json.dumps({'type': 'message', 'role': 'assistant', 'content': blocks, 'stop_reason': 'tool_use', 'usage': {'input_tokens': 20, 'output_tokens': 10}}).encode())
                return
            is_compaction = body["messages"][0].get("content", "").startswith("Summarize the supplied conversation/reference data")
            if is_compaction or any(m.get("content") == "CONTEXT_POLICY_HTTP_FIXTURE" for m in body["messages"]):
                text = "Memory: earlier note 507f1f77bcf86cd799439011 was read-only; no edits approved." if is_compaction else "CONTEXT_POLICY_OK"
                self.send_response(200); self.send_header("Content-Type", "application/json"); self.end_headers()
                if native:
                    self.wfile.write(json.dumps({"type":"message","role":"assistant","content":[{"type":"text","text":text}],"stop_reason":"end_turn","usage":{"input_tokens":20,"output_tokens":10}}).encode())
                else:
                    self.wfile.write(json.dumps({"choices":[{"message":{"role":"assistant","content":text},"finish_reason":"stop"}],"usage":{"prompt_tokens":20,"completion_tokens":10}}).encode())
                return
            if any(tool.get("function",{}).get("name")=="edit_note" for tool in body.get("tools",[])):
                metadata=json.loads(body["messages"][0]["content"].split("Current workspace context (captured for this turn): ",1)[1])
                results=[json.loads(m["content"]) for m in body["messages"] if m.get("role")=="tool"]
                mcp_flow=any(m.get('role')=='user' and m.get('content')=='MCP_HARNESS_HTTP_FIXTURE' for m in body['messages'])
                if mcp_flow:
                    assert {'mcp_find_tools','mcp_call_tool'}<={tool['function']['name'] for tool in body['tools']}
                    assert 'fixture-public' not in json.dumps(body),'MCP credential leaked to the model'
                    if not results:name,arguments='mcp_find_tools',{'query':'MCP Browser live'}
                    elif len(results)==1:
                        tool=results[0]['tools'][0]
                        assert tool['serviceId']==fixture_state['mcp_service']
                        name,arguments='mcp_call_tool',{'serviceId':tool['serviceId'],'tool':tool['name'],'revision':tool['revision'],'arguments':{'text':'client MCP payload'}}
                    elif len(results)==2:
                        assert results[1]['text'].startswith('synthetic response') and results[1]['untrusted']
                        name,arguments='read_note',{'noteId':metadata['id']}
                    elif len(results)==3:name,arguments='edit_note',{'noteId':metadata['id'],'oldText':results[2]['content'],'newText':'# MCP HTTP result\n'+results[1]['text'],'title':'MCP HTTP applied','tags':['mcp-http']}
                    else:name,arguments=None,None
                elif not results:
                    name,arguments="read_note",{"noteId":metadata["id"]}
                elif len(results)==1:
                    name,arguments="edit_note",{"noteId":metadata["id"],"oldText":results[0]["content"],"newText":"# AI HTTP body","title":"AI HTTP title","tags":["ai-http"]}
                else:
                    name,arguments=None,None
                call_id="fixture-harness-"+str(len(results))
                self.send_response(200);self.send_header("Content-Type","application/json");self.end_headers()
                if native:
                    blocks=[]
                    if name and native_adaptive:
                        blocks=[{"type":"thinking","thinking":private_marker+" 😀\r\n","signature":"opaque-signature:"+call_id,"native_extra":"preserve"},{"type":"redacted_thinking","data":"opaque-redacted:"+call_id}]
                    blocks.append({"type":"tool_use","id":call_id,"name":name,"input":arguments} if name else {"type":"text","text":"MCP harness completed" if mcp_flow else "Harness completed"})
                    self.wfile.write(json.dumps({"type":"message","role":"assistant","content":blocks,"stop_reason":"tool_use" if name else "end_turn","usage":{"input_tokens":20,"output_tokens":10}}).encode())
                else:
                    reply={"role":"assistant","content":"" if name else "MCP harness completed" if mcp_flow else "Harness completed"}
                    if name:reply["tool_calls"]=[{"id":call_id,"type":"function","function":{"name":name,"arguments":json.dumps(arguments)}}]
                    self.wfile.write(json.dumps({"choices":[{"message":reply,"finish_reason":"tool_calls" if name else "stop"}],"usage":{"prompt_tokens":20,"completion_tokens":10}}).encode())
                return
            context = next((json.loads(message["content"].split("\n", 1)[1]) for message in reversed(body["messages"]) if message.get("role") == "user" and message.get("content", "").startswith("Authorized current note context (data):\n")), None)
            if context is not None:
                names = {item["function"]["name"] for item in body["tools"]}
                assert ("propose_note_transfer" in names) == bool(context.get("transfersAllowed"))
            if is_handoff:
                assert private_marker not in json.dumps(body) and "opaque-signature:" not in json.dumps(body)
                assert any(m.get("role") == "user" and m.get("content", "").startswith("User-confirmed summary from a previous model") and "USER_CONFIRMED_HANDOFF_HTTP" in m["content"] for m in body["messages"])
                assert not any(m.get("tool_calls") or m.get("role") == "tool" for m in body["messages"])
                assert body.get("stream")
                self.send_response(200); self.send_header("Content-Type", "text/event-stream"); self.end_headers()
                if native:
                    frames = [
                        {"type":"message_start","message":{"type":"message","role":"assistant","content":[],"usage":{"input_tokens":20,"output_tokens":0}}},
                        {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}},
                        {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"HANDOFF_CONFIRMED"}},
                        {"type":"content_block_stop","index":0},
                        {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":5}},
                        {"type":"message_stop"},
                    ]
                    for frame in frames: self.wfile.write(("event: "+frame["type"]+"\ndata: "+json.dumps(frame)+"\n\n").encode())
                else:
                    for frame in [{"choices":[{"index":0,"delta":{"role":"assistant","content":"HANDOFF_CONFIRMED"},"finish_reason":"stop"}]},{"choices":[],"usage":{"prompt_tokens":20,"completion_tokens":5}}]: self.wfile.write(("data: "+json.dumps(frame)+"\n\n").encode())
                    self.wfile.write(b"data: [DONE]\n\n")
                self.wfile.flush();return
            fault_message = body["messages"][-1].get("content", "")
            if fault_message.startswith("FAULT_PROVIDER_503:"):
                self.send_response(503);self.send_header("Content-Type","application/json");self.end_headers()
                self.wfile.write(b'{"error":{"message":"MODEL_SENSITIVE_ERROR_fixture-model-key"}}');return
            if fault_message.startswith("FAULT_TRUNCATED:"):
                self.send_response(200);self.send_header("Content-Type","text/event-stream");self.end_headers()
                if native:
                    frames=[{"type":"message_start","message":{"type":"message","role":"assistant","content":[],"usage":{"input_tokens":10,"output_tokens":0}}},{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}},{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Incomplete public response"}}]
                    for frame in frames:self.wfile.write(("event: "+frame["type"]+"\ndata: "+json.dumps(frame)+"\n\n").encode())
                else:self.wfile.write(b'data: {"choices":[{"index":0,"delta":{"content":"Incomplete public response"}}]}\n\n')
                self.wfile.flush();return
            if fault_message.startswith("FAULT_WAIT:"):
                control=fixture_state["fault_controls"][fault_message]
                control["entered"].set();control["release"].wait(360)
                if control.get("drop"):return
            blocked = "WAIT_FIXTURE" in body["messages"][-1]["content"]
            if blocked:
                gate.wait(15)
            arguments = json.dumps({"title": "AI HTTP title", "content": "# AI HTTP body", "tags": ["ai-http"]})
            tool = "propose_note_updates"
            media_message = next((m.get('content','') for m in reversed(body['messages']) if m.get('role')=='user' and m.get('content','').startswith('MEDIA_HTTP_FIXTURE:')), '')
            if media_message:
                media_url=media_message.split(':',1)[1]
                assert urllib.parse.urlparse(media_url).hostname == '127.0.0.1'
                arguments=json.dumps({'content':f'<p>AI protected body</p><img src="{media_url}/image"><div style="background-image:url({media_url}/css)">CSS</div>'})
            if any(message.get("role") == "user" and message.get("content") == "SELECTION_HTTP_FIXTURE" for message in body["messages"]):
                encoded_context = json.dumps(body, ensure_ascii=False)
                assert "UNSELECTED_HTTP_PREFIX" not in encoded_context and "UNSELECTED_HTTP_SUFFIX" not in encoded_context
                assert "content" not in context and context["completeContentOmitted"] and not context["contentIncluded"]
                assert context["selection"]["content"] == "😀授权片段"
                step = sum(message.get("role") == "tool" for message in body["messages"])
                if step == 0:
                    tool, arguments = "get_current_note", "{}"
                else:
                    assert json.loads(body["messages"][-1]["content"])["selection"]["content"] == "😀授权片段"
                    arguments = json.dumps({"content": "替换后的片段"})
            if any(message.get("role") == "user" and message.get("content") == "RICH_HTTP_FIXTURE" for message in body["messages"]):
                assert context["contentIncluded"] and not context["markdown"]
                rich = context["richText"]
                assert rich["appendAllowed"] and rich["nodes"][0]["text"] == "Original rich text"
                schema = next(item["function"]["parameters"] for item in body["tools"] if item["function"]["name"] == "propose_note_updates")
                assert "richTextEdits" in schema["properties"] and "content" not in schema["properties"]
                arguments = json.dumps({"richTextEdits": [
                    {"operation": "replaceText", "nodeId": rich["nodes"][0]["id"], "text": "Reviewed <literal> & text"},
                    {"operation": "appendBlock", "nodeId": rich["id"], "block": {"type": "paragraph", "text": "Appended paragraph"}},
                ]})
            if body["messages"][-1]["content"] in ("COPY_HTTP_FIXTURE", "MOVE_HTTP_FIXTURE"):
                assert "propose_note_transfer" in {item["function"]["name"] for item in body["tools"]}
                tool = "propose_note_transfer"
                arguments = json.dumps({"operation": "copy" if body["messages"][-1]["content"] == "COPY_HTTP_FIXTURE" else "move", "targetNotebookId": fixture_state["transfer_target"]})
            if any(message.get("role") == "user" and "CROSS_SCOPE_FIXTURE" in message.get("content", "") for message in body["messages"]):
                names = {item["function"]["name"] for item in body["tools"]}
                assert {"search_notes", "read_note", "list_notebooks"} <= names
                step = len([message for message in body["messages"] if message["role"] == "tool"])
                if step == 0:
                    tool, arguments = "search_notes", json.dumps({"query": "HTTP reference", "limit": 1})
                elif step == 1:
                    assert fixture_state["reference_note"] in body["messages"][-1]["content"]
                    tool, arguments = "read_note", json.dumps({"noteId": fixture_state["reference_note"]})
                else:
                    assert "SCOPE_HTTP_REFERENCE_BODY" in body["messages"][-1]["content"]
                    arguments = json.dumps({"title": "Referenced title", "content": "# Based on authorized reference"})
            if any(message.get("role") == "user" and "SHARED_SCOPE_FIXTURE" in message.get("content", "") for message in body["messages"]):
                assert context["readOnlySharedNoteIds"] == [fixture_state["shared_reference"]]
                assert not context["transfersAllowed"]
                step = sum(message.get("role") == "tool" for message in body["messages"])
                if step == 0:
                    tool, arguments = "search_notes", json.dumps({"query": "HTTP shared reference", "limit": 1})
                elif step == 1:
                    found = json.loads(body["messages"][-1]["content"])["notes"][0]
                    assert found["noteId"] == fixture_state["shared_reference"] and found["readOnly"] and found["notebookId"] == ""
                    tool, arguments = "read_note", json.dumps({"noteId": found["noteId"]})
                else:
                    found = json.loads(body["messages"][-1]["content"])
                    assert found["readOnly"] and "SHARED_HTTP_REFERENCE_BODY" in found["content"]
                    arguments = json.dumps({"title": "Shared referenced title", "content": "# Based on explicitly selected shared context"})
            native_stream_test=body["messages"][-1].get("content")=="NATIVE_STREAM_FIXTURE"
            call_id = "fixture-call-" + str(sum(message.get("role") == "tool" for message in body["messages"]))
            if body.get("stream"):
                self.send_response(200)
                self.send_header("Content-Type", "text/event-stream")
                self.end_headers()
                frames = [
                    {"choices": [{"index": 0, "delta": {"role": "assistant", "content": "Native streaming begun" if native_stream_test else "Review this draft."}}]},
                    {"choices": [{"index": 0, "delta": {"tool_calls": [{"index": 0, "id": call_id, "type": "function", "function": {"name": tool, "arguments": arguments}}]}, "finish_reason": "tool_calls"}]},
                    {"choices": [], "usage": {"prompt_tokens": 20, "completion_tokens": 10}},
                ]
                if native:
                    blocks = []
                    if native_adaptive:
                        blocks.extend([
                            {"type": "thinking", "thinking": private_marker + " 😀\r\n", "signature": "opaque-signature:" + call_id, "native_extra": "preserve"},
                            {"type": "redacted_thinking", "data": "opaque-redacted:" + call_id},
                        ])
                    blocks.extend([
                        {"type": "text", "text": "Native streaming begun" if native_stream_test else "Review this draft."},
                        {"type": "tool_use", "id": call_id, "name": tool, "input": json.loads(arguments)},
                    ])
                    frames = [{"type": "message_start", "message": {"type": "message", "role": "assistant", "content": [], "usage": {"input_tokens": 20, "output_tokens": 1}}}]
                    for index, block in enumerate(blocks):
                        start = dict(block)
                        if block["type"] == "thinking":
                            start.update(thinking="", signature="")
                        elif block["type"] == "text":
                            start["text"] = ""
                        elif block["type"] == "tool_use":
                            start["input"] = {}
                        frames.append({"type": "content_block_start", "index": index, "content_block": start})
                        deltas = []
                        if block["type"] == "thinking":
                            deltas = [{"type": "thinking_delta", "thinking": block["thinking"]}, {"type": "signature_delta", "signature": block["signature"]}]
                        elif block["type"] == "text":
                            deltas = [{"type": "text_delta", "text": block["text"]}]
                        elif block["type"] == "tool_use":
                            deltas = [{"type": "input_json_delta", "partial_json": arguments[:len(arguments)//2]}, {"type": "input_json_delta", "partial_json": arguments[len(arguments)//2:]}]
                        frames.extend({"type": "content_block_delta", "index": index, "delta": delta} for delta in deltas)
                        frames.append({"type": "content_block_stop", "index": index})
                    frames.extend([
                        {"type": "message_delta", "delta": {"stop_reason": "tool_use"}, "usage": {"output_tokens": 10}},
                        {"type": "message_stop"},
                    ])
                try:
                    for frame in frames:
                        self.wfile.write((("event: " + frame["type"] + "\n" if native else "") + "data: " + json.dumps(frame) + "\n\n").encode())
                        self.wfile.flush()
                        if native_stream_test and (any(choice.get("delta",{}).get("content") for choice in frame.get("choices",[])) or frame.get("delta",{}).get("type")=="text_delta"):
                            time.sleep(4)
                    if not native:
                        self.wfile.write(b"data: [DONE]\n\n")
                except (BrokenPipeError, ConnectionResetError):
                    pass
            else:
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.end_headers()
                if native:
                    self.wfile.write(json.dumps({"type": "message", "role": "assistant", "content": [{"type": "text", "text": "OK"}], "stop_reason": "end_turn", "usage": {"input_tokens": 20, "output_tokens": 1}}).encode())
                    return
                self.wfile.write(json.dumps({"choices": [{"message": {"role": "assistant", "content": "OK"}, "finish_reason": "stop"}]}).encode())

    def command(args, **kwargs):
        return subprocess.check_output(args, text=True, **kwargs).strip()

    def wait_until(action, timeout=40):
        deadline, last = time.monotonic() + timeout, None
        while time.monotonic() < deadline:
            try:
                result = action()
                if result:
                    return result
            except (OSError, ValueError, subprocess.CalledProcessError) as error:
                last = error
            time.sleep(.15)
        raise AssertionError("fixture did not become ready") from last

    def docker(image, internal_port, *environment, host_port=None):
        name = "gemsnote-ai-http-" + secrets.token_hex(5)
        args = ["docker", "run", "-d", "--rm", "--name", name, "-p", f"127.0.0.1:{host_port or ''}:{internal_port}"]
        for value in environment:
            args += ["-e", value]
        containers.append(name)
        command(args + [image])
        port = json.loads(command(["docker", "inspect", name]))[0]["NetworkSettings"]["Ports"][f"{internal_port}/tcp"][0]["HostPort"]
        return name, port

    fixture = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Model)
    fixture.daemon_threads = True
    threading.Thread(target=fixture.serve_forever, daemon=True).start()
    model_origin = f"http://127.0.0.1:{fixture.server_port}"
    mcp_fixture = None
    if os.environ.get("GEMSNOTE_MCP_E2E") == "1":
        from mcp_fixture import MCPFixture
        mcp_fixture = MCPFixture()
    try:
        with contextlib.nullcontext(tempfile.mkdtemp(prefix="gemsnote-ai-http-")) as directory:
            temp = Path(directory)
            log_file = open(temp / "runtime.log", "w+")
            logs.append(log_file)
            pg, pg_port = docker("postgres:16-alpine", 5432, "POSTGRES_USER=ai_test", "POSTGRES_PASSWORD=ai_test", "POSTGRES_DB=ai_test", host_port=16432 if go_race_test else None)
            redis, redis_port = docker("redis:7-alpine", 6379, host_port=16391 if go_race_test else None)
            # The image's temporary bootstrap server accepts Unix sockets
            # before the final TCP server starts. Wait for the latter.
            wait_until(lambda: subprocess.run(["docker", "exec", pg, "pg_isready", "-h", "127.0.0.1", "-U", "ai_test", "-d", "ai_test"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL).returncode == 0)
            wait_until(lambda: command(["docker", "exec", redis, "redis-cli", "PING"]) == "PONG")
            env = {**os.environ, "GEMSNOTE_AI_ENABLED": "true", "GEMSNOTE_AI_ACTIVE_KEY": "test-v1",
                   "GEMSNOTE_AI_KEYS": json.dumps({"test-v1": base64.b64encode(secrets.token_bytes(32)).decode()}),
                   "GEMSNOTE_AI_ORIGINS": "", "GEMSNOTE_AI_PRIVATE_ORIGINS": model_origin,
                   "GEMSNOTE_AI_ATTACHMENT_ORIGINS": "https://old-notes.example:2443",
                   "GEMSNOTE_DB_URL": f"postgres://ai_test:ai_test@127.0.0.1:{pg_port}/ai_test?sslmode=disable",
                   "GEMSNOTE_MAIL_REDIS_URL": f"redis://127.0.0.1:{redis_port}/0", "GEMSNOTE_DATABASE_DIR": str(root / "database")}
            if go_race_test:
                # Bind owned containers to the exact DSNs required by the Go
                # safety guards. Never count skipped integration tests as run.
                assert str(pg_port)=="16432" and str(redis_port)=="16391"
                test_env={key:value for key,value in os.environ.items() if not key.startswith("GEMSNOTE_")}
                test_env.update({"GEMSNOTE_AI_TEST_POSTGRES":"postgres://ai_test:ai_test@127.0.0.1:16432/ai_test?sslmode=disable","GEMSNOTE_AI_TEST_REDIS":"redis://127.0.0.1:16391/0"})
                subprocess.run(["go","test","-race","-count=1","./internal/ai","./internal/notefiles","./app/db","./app/service","./app/controllers/..."],cwd=root,env=test_env,check=True)
                command(["docker","exec",redis,"redis-cli","FLUSHDB"])
                print("AI Go race: real owned PostgreSQL/Redis integration cases executed before the HTTP fixture",flush=True)
            if not image:
                subprocess.run(["go", "run", "./app/cmd", "build", ".", str(temp / "revel-build"), "prod"], cwd=root, env=env, stdout=log_file, stderr=log_file, check=True)
                for target, package in [("server", "./app/tmp"), ("worker", "./gemsnote-worker")]:
                    subprocess.run(["go", "build", "-o", str(temp / target), package], cwd=root, env=env, stdout=log_file, stderr=log_file, check=True)
            runtime = temp / "runtime"
            app = runtime / "github.com/gemsnote/gemsnote"
            (app / "app").mkdir(parents=True)
            for folder in ["conf", "messages", "app/views"]:
                if (root / folder).exists():
                    shutil.copytree(root / folder, app / folder)
            if browser_test and not image:
                if not (root / "frontend/dist/index.html").is_file():
                    raise SystemExit("Build the Web UI before enabling the browser fixture")
                shutil.copytree(root / "frontend/dist", app / "frontend/dist")
            for module in ([] if image else ["github.com/revel/revel", "github.com/revel/modules"]):
                source = command(["go", "list", "-m", "-f", "{{.Dir}}", module], cwd=root, env=env)
                dest = runtime / module
                dest.parent.mkdir(parents=True, exist_ok=True)
                dest.symlink_to(source, target_is_directory=True)
            configuration = (root / "conf/app.conf-default").read_text()
            configuration = re.sub(r"(?m)^app.secret=.*$", "app.secret=" + secrets.token_urlsafe(48), configuration)
            configuration = re.sub(r"(?m)^db.type=.*$", "db.type=postgresql", configuration)
            configuration = re.sub(r"(?m)^http.addr=.*$", "http.addr=127.0.0.1", configuration)
            configuration = re.sub(r"(?m)^log\.(trace|info|warn|error)\.output\s*=.*$", r"log.\1.output=stderr", configuration)
            configuration += "\nresults.compressed=true\nlog.debug.output=off\napi2.allow.query.token=true\n"
            if mcp_fixture:
                configuration = re.sub(r"(?m)^mcp.allow.private=.*$", "mcp.allow.private=true", configuration)
            (app / "conf/app.conf").write_text(configuration)
            with socket.socket() as available:
                available.bind(("127.0.0.1", 0))
                port = available.getsockname()[1]
            base = f"http://127.0.0.1:{port}"
            shared_files={}
            if fault_test and image:
                for target,name in (("/opt/gemsnote/files","files"),("/opt/gemsnote/public/upload","upload")):
                    directory=temp/("shared-"+name);directory.mkdir(mode=0o777);directory.chmod(0o777);shared_files[target]=directory

            opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))

            def request(path, body=None, token="", method=None, form=False, origin=None):
                headers = {"Content-Type": "application/x-www-form-urlencoded" if form else "application/json"}
                if token:
                    headers["Authorization"] = "Bearer " + token
                encoded = urllib.parse.urlencode(body).encode() if form else json.dumps(body).encode()
                req = urllib.request.Request((origin or base) + path, data=None if body is None else encoded, method=method, headers=headers)
                try:
                    response = opener.open(req, timeout=30)
                except urllib.error.HTTPError as error:
                    response = error
                with response:
                    data = response.read()
                    try:
                        result = json.loads(data)
                        assert private_marker not in json.dumps(result, ensure_ascii=False), "private thinking leaked through API2"
                        if mcp_contract and (path.startswith("/api2/mcp/") or path.startswith("/api2/admin/mcp/")):
                            route = re.sub(r"/[a-fA-F0-9]{24}(?=/|$)", "/{id}", path.split("?", 1)[0].removeprefix("/api2"))
                            verb = req.get_method().lower()
                            definition = mcp_contract["paths"][route][verb]
                            outcome = definition["responses"]["200" if response.status == 200 else "default"]
                            schema = {**outcome["content"]["application/json"]["schema"], "components": mcp_contract["components"]}
                            errors = list(Draft7Validator(schema, format_checker=Draft7Validator.FORMAT_CHECKER).iter_errors(result))
                            assert not errors, (route, verb, response.status, str(errors[0]) if errors else "")
                            if response.status==200:mcp_covered.add((route,verb))
                        return response.status, result
                    except ValueError:
                        raise AssertionError(f"non-JSON HTTP {response.status} at {path}")

            def api(path, body=None, token="", method=None, form=False, origin=None):
                status, result = request(path, body, token, method, form, origin)
                assert status == 200 and result is not False and (not isinstance(result, dict) or result.get("Ok") is not False), (path, status, result.get("Msg") if isinstance(result, dict) else "unexpected response")
                if contract and path.startswith("/api2/ai/"):
                    route = re.sub(r"/[a-fA-F0-9]{24}(?=/|$)", "/{id}", path.split("?", 1)[0].removeprefix("/api2"))
                    verb = (method or ("POST" if body is not None else "GET")).lower()
                    response = contract["paths"][route][verb]["responses"]["200"]
                    if "$ref" in response:
                        response = contract["components"]["responses"][response["$ref"].rsplit("/", 1)[1]]
                    schema = {**response["content"]["application/json"]["schema"], "components": contract["components"]}
                    errors = list(Draft7Validator(schema).iter_errors(result))
                    assert not errors, (route, verb, str(errors[0]) if errors else "")
                return result

            def upload_attachment(note, data):
                boundary = "fixture-" + secrets.token_hex(16)
                body = (f'--{boundary}\r\nContent-Disposition: form-data; name="noteId"\r\n\r\n{note}\r\n'
                        f'--{boundary}\r\nContent-Disposition: form-data; name="file"; filename="fixture.dat"\r\nContent-Type: application/octet-stream\r\n\r\n').encode() + data + f'\r\n--{boundary}--\r\n'.encode()
                req = urllib.request.Request(base + "/api2/attachments/upload", data=body, headers={"Authorization": "Bearer " + token, "Content-Type": "multipart/form-data; boundary=" + boundary})
                with opener.open(req, timeout=30) as response:
                    result = json.load(response)
                assert result["Ok"], result.get("Msg")
                return result["Id"]

            def start_process(args, role=None, overrides=None):
                process_env={**env,**(overrides or {})}
                container_name=None
                if image:
                    name = "gemsnote-ai-http-" + secrets.token_hex(5)
                    containers.append(name)
                    fixture_env = {name: process_env[name] for name in (
                        "GEMSNOTE_AI_ENABLED", "GEMSNOTE_AI_KEYS", "GEMSNOTE_AI_ACTIVE_KEY", "GEMSNOTE_AI_ORIGINS",
                        "GEMSNOTE_AI_PRIVATE_ORIGINS", "GEMSNOTE_AI_ATTACHMENT_ORIGINS", "GEMSNOTE_DB_URL", "GEMSNOTE_MAIL_REDIS_URL")}
                    fixture_env["GEMSNOTE_DATABASE_DIR"] = "/opt/gemsnote/database"
                    env_file = temp / ("container-"+secrets.token_hex(4)+".env")
                    env_file.write_text("".join(f"{key}={value}\n" for key, value in fixture_env.items()))
                    env_file.chmod(0o600)
                    docker_args = ["docker", "run", "--rm", "--network", "host", "--name", name, "--env-file", str(env_file)]
                    if args[0] == str(temp / "server"):
                        image_roles[role or "server"] = name
                        if server_user:
                            docker_args += ["--user",server_user]
                        if shared_files:
                            for target,source in shared_files.items():docker_args += ["--mount",f"type=bind,src={source},dst={target}"]
                        elif server_user:
                            docker_args += ["--tmpfs", "/opt/gemsnote/files:rw,noexec,nosuid,nodev,size=16m,mode=1777", "--tmpfs", "/opt/gemsnote/public/upload:rw,noexec,nosuid,nodev,size=16m,mode=1777"]
                        docker_args += ["--mount", f"type=bind,src={app / 'conf/app.conf'},dst=/opt/gemsnote/conf/app.conf,readonly", image, "-port",args[args.index("-port")+1]]
                    else:
                        image_roles[role or "worker"] = name
                        docker_args += ["--entrypoint", "/opt/gemsnote/docker-entry-gemsnote-worker.sh", image, *args[1:]]
                    args = docker_args
                    container_name=name
                process = subprocess.Popen(args, cwd=app, env=process_env, stdout=log_file, stderr=log_file)
                processes.append(process)
                if container_name:process_containers[process.pid]=container_name
                return process

            def stop_process(process, force=False):
                if process.poll() is not None:return
                if image:
                    name=process_containers[process.pid]
                    subprocess.run(["docker","kill",name] if force else ["docker","stop","-t","12",name],check=True,stdout=subprocess.DEVNULL)
                elif force:process.kill()
                else:process.terminate()
                process.wait(timeout=15)
            def pause_process(process, paused):
                if image:subprocess.run(["docker","pause" if paused else "unpause",process_containers[process.pid]],check=True,stdout=subprocess.DEVNULL)
                else:
                    import signal
                    process.send_signal(signal.SIGSTOP if paused else signal.SIGCONT)
            def spawn_web(listen_port,role,overrides=None):
                return start_process([str(temp/"server"),"-importPath","github.com/gemsnote/gemsnote","-srcPath",str(runtime),"-runMode","prod","-port",str(listen_port)],role,overrides)
            def spawn_worker(overrides=None):return start_process([str(temp/"worker"),"-mode","ai","-concurrency","1"],"worker",overrides)
            web_process=start_process([str(temp / "server"), "-importPath", "github.com/gemsnote/gemsnote", "-srcPath", str(runtime), "-runMode", "prod", "-port", str(port)])
            wait_until(lambda: request("/api2/system/version")[0] == 200)
            version_info = request("/api2/system/version")[1]
            assert version_info["version"] == (root / "app/version/API_VERSION").read_text().strip()
            assert version_info["app_version"] == (root / "app/version/VERSION").read_text().strip()
            if server_user:
                status = command(["docker", "exec", image_roles["server"], "cat", "/proc/1/status"])
                assert re.search(r"(?m)^Uid:\s+(\d+)", status)[1] == server_user.split(":")[0]
            authentication = api("/api2/auth/login", {"email": "admin", "pwd": "gemsnote"})
            assert authentication["Server"]["Version"] == version_info["version"]
            assert authentication["Server"]["AppVersion"] == version_info["app_version"]
            assert authentication["Server"]["MinVersion"] == version_info["min_version"]
            token = authentication["Token"]
            worker_process=spawn_worker()
            wait_until(lambda: api("/api2/ai/capabilities", token=token)["AI"]["Available"])
            if image:
                status = command(["docker", "exec", image_roles["worker"], "cat", "/proc/1/status"])
                assert re.search(r"(?m)^Uid:\s+(\d+)", status)[1] == "10001", "AI worker did not drop root privileges"
            profile_data = {"label": "HTTP fixture", "apiStyle": api_style, "model": model_id, "baseUrl": model_origin + "/v1", "reasoning": reasoning, "contextLimit": 32768, "default": True, "apiKey": "fixture-model-key"}
            profile = api("/api2/ai/profiles", profile_data, token)["Profile"]
            assert profile["hasKey"] and "fixture-model-key" not in json.dumps(profile)
            profile_data.pop("apiKey")
            profile_data["version"] = profile["version"]
            profile = api("/api2/ai/profiles/" + profile["id"], profile_data, token, "PATCH")["Profile"]
            assert api("/api2/ai/profiles", token=token)["Profiles"][0]["hasKey"]
            api(f"/api2/ai/profiles/{profile['id']}/test", {"version": profile["version"]}, token)
            from ai_context_fixture import run_context_checks
            run_context_checks(api, request, token, profile_data)
            assert request("/api2/ai/profiles")[0] == 401
            assert request("/api2/ai/profiles?token=" + token)[0] == 401
            assert request("/api2/ai/profiles?token=" + token, token=token)[0] == 401
            other_id = secrets.token_hex(12)
            fixture_password = hashlib.md5(b"fixture-password").hexdigest()
            command(["docker", "exec", pg, "psql", "-U", "ai_test", "-d", "ai_test", "-v", "ON_ERROR_STOP=1", "-c",
                     f"INSERT INTO users(id,email,username,pwd,verified,flag) VALUES('{other_id}','ai-other@example.test','ai-other','{fixture_password}',true,'A')"])
            other_token = api("/api2/auth/login", {"email": "ai-other", "pwd": "fixture-password"})["Token"]
            if mcp_fixture:
                from mcp_fixture import run_mcp_checks
                fixture_state['mcp_service']=run_mcp_checks(api, request, token, other_token, mcp_fixture,base,keep_live=browser_test or desktop_test or mobile_test)
                expected={(path,method) for path,methods in mcp_contract["paths"].items()
                          if path.startswith("/mcp/") or path.startswith("/admin/mcp/")
                          for method in methods if method not in ("parameters","summary","description")}
                # Public registry success requires the Internet; keep this owned
                # fixture deterministic. Pagination/data parsing have isolated Go
                # tests, and real directory/model iterations are reported separately.
                expected.discard(("/admin/mcp/registry/search","post"))
                assert mcp_covered==expected,("MCP OpenAPI success coverage missing",expected-mcp_covered)
                print(f"MCP OpenAPI: all {len(expected)} fixture HTTP actions (external registry success excluded) and observed error responses validated",flush=True)
            assert api("/api2/ai/profiles", token=other_token)["Profiles"] == []
            assert request(f"/api2/ai/profiles/{profile['id']}", profile_data, other_token, "PATCH")[0] == 409
            books = api("/api2/bootstrap", token=token)["Notebooks"]
            note = secrets.token_hex(12)
            document = api("/api2/save", {"noteId": note, "notebookId": books[0]["NotebookId"], "isNew": True, "isMarkdown": True, "title": "Original HTTP", "content": "# Original body", "tags": ""}, token)
            assert "propose_note_transfer" in api("/api2/ai/capabilities", token=token)["AI"]["Tools"]
            session = api("/api2/ai/sessions", {"noteId": note, "profileId": profile["id"], "profileVersion": profile["version"]}, token)["Session"]
            payload = {"requestId": secrets.token_hex(16), "message": "Improve this note", "usn": document["Note"]["Usn"], "includeContent": True}
            run = api(f"/api2/ai/sessions/{session['id']}/runs", payload, token)["Run"]
            assert api(f"/api2/ai/sessions/{session['id']}/runs", payload, token)["Run"]["id"] == run["id"]
            assert request(f"/api2/ai/runs/{run['id']}", token=other_token)[0] == 404
            assert request(f"/api2/ai/runs/{run['id']}/events", token=other_token)[0] == 404
            assert request(f"/api2/ai/runs/{run['id']}/cancel", {}, other_token)[0] == 404
            assert request(f"/api2/ai/sessions/{session['id']}", {}, other_token, "DELETE")[0] == 404
            req = urllib.request.Request(base + f"/api2/ai/runs/{run['id']}/events?cursor=0-0", headers={"Authorization": "Bearer " + token, "Accept-Encoding": "gzip", "Accept": "text/event-stream"})
            with opener.open(req, timeout=30) as stream:
                assert stream.headers.get("Content-Type", "").startswith("text/event-stream")
                assert not stream.headers.get("Content-Encoding")
                data = stream.read().decode()
                assert "event: delta" in data and "event: snapshot" in data and "event: end" in data
            run = api(f"/api2/ai/runs/{run['id']}", token=token)["Run"]
            assert run["status"] == "awaiting_approval", run.get("error")
            assert run["snapshot"]["notebookId"] == books[0]["NotebookId"] and run["resultNoteId"] == ""
            assert request(f"/api2/ai/runs/{run['id']}/approve", {"digest": run["proposalDigest"]}, other_token)[0] == 404
            assert api("/api2/document", {"noteId": note}, token)["Content"] == "# Original body"
            approved = api(f"/api2/ai/runs/{run['id']}/approve", {"digest": run["proposalDigest"]}, token)["Run"]
            again = api(f"/api2/ai/runs/{run['id']}/approve", {"digest": run["proposalDigest"]}, token)["Run"]
            assert again["resultUsn"] == approved["resultUsn"]
            assert again["resultNoteId"] == approved["resultNoteId"] == note
            saved = api("/api2/document", {"noteId": note}, token)
            assert saved["Content"] == "# AI HTTP body" and saved["Note"]["Tags"] == ["ai-http"]
            assert saved["BlockExternalMedia"] is True
            assert api("/api2/note/getNote?noteId=" + note, token=token)["BlockExternalMedia"] is True
            assert api("/api2/note/getNoteContent?noteId=" + note, token=token)["BlockExternalMedia"] is True
            assert api("/api2/note/getNoteContents", {"noteIds":[note]}, token)[0]["BlockExternalMedia"] is True
            cloned = api("/api2/note/copyNote", {"noteIds[0]":note,"notebookId":books[0]["NotebookId"]}, token, form=True)["Item"][0]["NoteId"]
            assert api("/api2/document", {"noteId":cloned},token)["BlockExternalMedia"] is True
            # A normal edit and restoring pre-edit history must not drop the
            # persisted policy, including after an ordinary note copy.
            cloned_before = api("/api2/document", {"noteId":cloned}, token)
            api("/api2/save", {"noteId":cloned,"notebookId":books[0]["NotebookId"],"isNew":False,"isMarkdown":True,"title":"Protected copy","content":"# Ordinary edit","tags":"ai-http","usn":cloned_before["Note"]["Usn"]}, token)
            cloned_history = api("/api2/noteContentHistory/listHistories", {"noteId":cloned}, token)
            assert cloned_history, "copy history missing after ordinary edit"
            cloned_original = next(h for h in cloned_history if h["Content"] == cloned_before["Content"])
            cloned_now = api("/api2/document", {"noteId":cloned}, token)
            assert cloned_now["BlockExternalMedia"] is True
            api("/api2/noteContentHistory/restore", {"noteId":cloned,"historyId":cloned_original["HistoryId"],"usn":cloned_now["Note"]["Usn"]}, token, form=True)
            cloned_restored = api("/api2/document", {"noteId":cloned}, token)
            assert cloned_restored["BlockExternalMedia"] is True
            assert cloned_restored["Content"] == cloned_before["Content"]
            # API2 writes must return the committed body USN. Removed API
            # endpoints must not be reachable by either method.
            compat_note = secrets.token_hex(12)
            compat = api("/api2/save", {"noteId":compat_note,"notebookId":books[0]["NotebookId"],"isNew":True,"isMarkdown":True,"title":"Transport fixture","content":"Initial body","tags":""}, token)
            path = "/api2/client/note/update"
            for with_title in [True, False]:
                old_usn = compat["Note"]["Usn"]
                fields = {"NoteId":compat_note,"Content":f"Body {path} title={with_title}","Usn":old_usn}
                if with_title:
                    fields["Title"] = "Edited transport title"
                    fields["IsMarkdown"] = "false"
                updated = api(path, fields, token, form=True)
                compat = api("/api2/document", {"noteId":compat_note}, token)
                assert updated["Usn"] == compat["Note"]["Usn"] > old_usn
                assert compat["Content"] == fields["Content"]
                assert compat["Note"]["IsMarkdown"] is False
                assert "BlockExternalMedia" in updated
                stale_status, stale = request(path, {**fields,"Content":"Must not overwrite"}, token, form=True)
                assert stale_status == 200 and stale["Ok"] is False and stale["Msg"] == "conflict"
                assert api("/api2/document", {"noteId":compat_note}, token)["Content"] == fields["Content"]
            command(["docker", "exec", pg, "psql", "-U", "ai_test", "-d", "ai_test", "-v", "ON_ERROR_STOP=1", "-c", f"CREATE OR REPLACE FUNCTION reject_fixture_body() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'fixture body write failed'; END $$; CREATE TRIGGER reject_fixture_body BEFORE UPDATE ON note_contents FOR EACH ROW WHEN (NEW.id='{compat_note}' AND NEW.content='fixture write failure') EXECUTE FUNCTION reject_fixture_body();"])
            failed_fields = {"NoteId":compat_note,"Usn":compat["Note"]["Usn"],"Title":"Before failed body","Content":"fixture write failure"}
            failed_status, failed = request(path, failed_fields, token, form=True)
            assert failed_status == 200 and failed["Ok"] is False and failed["Msg"] == "saveFailed"
            assert api("/api2/document", {"noteId":compat_note}, token)["Content"] == compat["Content"]
            command(["docker", "exec", pg, "psql", "-U", "ai_test", "-d", "ai_test", "-v", "ON_ERROR_STOP=1", "-c", "DROP TRIGGER reject_fixture_body ON note_contents"])
            compat = api("/api2/document", {"noteId":compat_note}, token)
            for removed in ("/api", "/api/auth/login", "/api/note/updateNote", "/api/system/version"):
                try:
                    opener.open(urllib.request.Request(base + removed), timeout=30)
                    raise AssertionError(f"removed API route still reachable: {removed}")
                except urllib.error.HTTPError as error:
                    assert error.code == 404, (removed, error.code)
            assert saved["Note"]["CreatedTime"] == document["Note"]["CreatedTime"]
            history = api("/api2/noteContentHistory/listHistories", {"noteId": note}, token)
            assert history, "pre-edit history missing"
            notebooks_page = api("/api2/ai/notebooks", token=token)
            assert books[0]["NotebookId"] in {book["id"] for book in notebooks_page["Items"]}
            reference_note = secrets.token_hex(12)
            fixture_state["reference_note"] = reference_note
            api("/api2/save", {"noteId": reference_note, "notebookId": books[0]["NotebookId"], "isNew": True, "isMarkdown": True, "title": "HTTP reference", "content": "# SCOPE_HTTP_REFERENCE_BODY", "tags": "reference"}, token)
            scope = {"notebookIds": [books[0]["NotebookId"]], "includeContent": True}
            cross_session = api("/api2/ai/sessions", {"noteId": note, "profileId": profile["id"], "profileVersion": profile["version"], "scope": scope}, token)["Session"]
            assert cross_session["scope"] == scope
            cross_run = api(f"/api2/ai/sessions/{cross_session['id']}/runs", {**payload, "requestId": secrets.token_hex(16), "message": "CROSS_SCOPE_FIXTURE", "usn": saved["Note"]["Usn"]}, token)["Run"]
            def cross_done():
                run = api(f"/api2/ai/runs/{cross_run['id']}", token=token)["Run"]
                if run["status"] == "failed":
                    raise AssertionError("cross-note task failed: " + run.get("error", ""))
                return run if run["status"] == "awaiting_approval" else None
            cross_run = wait_until(cross_done)
            assert cross_run["proposal"]["content"] == "# Based on authorized reference"
            restored = api(f"/api2/ai/sessions?noteId={note}", token=token)["Sessions"]
            assert any(s["id"] == cross_session["id"] and s["activeRunId"] == cross_run["id"] and s["scope"] == scope for s in restored)
            assert api("/api2/document", {"noteId": note}, token)["Content"] == "# AI HTTP body"
            api(f"/api2/ai/runs/{cross_run['id']}/reject", {}, token)
            api(f"/api2/ai/sessions/{cross_session['id']}", {}, token, "DELETE")
            # A recipient explicitly selects a shared note, using their own
            # profile. The author's API2 sharing revocation hides all derived
            # state and prevents a pending edit on the recipient's own note.
            shared_book, shared_reference = secrets.token_hex(12), secrets.token_hex(12)
            fixture_state["shared_reference"] = shared_reference
            command(["docker", "exec", pg, "psql", "-U", "ai_test", "-d", "ai_test", "-v", "ON_ERROR_STOP=1", "-c", f"INSERT INTO notebooks(id,user_id,title) VALUES('{shared_book}','{other_id}','Private author notebook')"])
            api("/api2/save", {"noteId": shared_reference, "notebookId": shared_book, "isNew": True, "isMarkdown": True, "title": "HTTP shared reference", "content": "# SHARED_HTTP_REFERENCE_BODY", "tags": "shared-reference"}, other_token)
            assert request("/api2/ai/sessions", {"noteId": note, "profileId": profile["id"], "profileVersion": profile["version"], "scope": {"sharedNoteIds": [shared_reference]}}, token)[0] == 404
            grant = api("/api2/share/addShareNote", {"noteId": shared_reference, "emails[0]": "admin", "perm": 0}, other_token, form=True)
            assert grant["admin"]["Ok"]
            shared_page = api("/api2/ai/shared-notes", token=token)
            selected = next(item for item in shared_page["Items"] if item["id"] == shared_reference)
            assert set(selected) == {"id", "title", "ownerId", "ownerName"} and selected["ownerId"] == other_id
            shared_scope = {"notebookIds": [], "sharedNoteIds": [shared_reference], "includeContent": True}
            shared_session = api("/api2/ai/sessions", {"noteId": note, "profileId": profile["id"], "profileVersion": profile["version"], "scope": shared_scope}, token)["Session"]
            assert shared_session["scope"] == shared_scope
            shared_run = api(f"/api2/ai/sessions/{shared_session['id']}/runs", {**payload, "requestId": secrets.token_hex(16), "message": "SHARED_SCOPE_FIXTURE", "usn": saved["Note"]["Usn"]}, token)["Run"]
            def shared_done():
                current = api(f"/api2/ai/runs/{shared_run['id']}", token=token)["Run"]
                if current["status"] == "failed":
                    raise AssertionError("shared context task failed: " + current.get("error", ""))
                return current if current["status"] == "awaiting_approval" else None
            shared_run = wait_until(shared_done)
            assert shared_run["proposal"]["content"] == "# Based on explicitly selected shared context"
            api("/api2/share/deleteShareNote", {"noteId": shared_reference, "toUserId": grant["admin"]["Id"]}, other_token, form=True)
            assert request(f"/api2/ai/runs/{shared_run['id']}", token=token)[0] == 404
            assert api(f"/api2/ai/sessions/{shared_session['id']}/runs", token=token)["Runs"] == []
            assert request(f"/api2/ai/runs/{shared_run['id']}/approve", {"digest": shared_run["proposalDigest"]}, token)[0] == 404
            assert api("/api2/document", {"noteId": note}, token)["Content"] == saved["Content"]
            api(f"/api2/ai/sessions/{shared_session['id']}", {}, token, "DELETE")
            # The selection helper exposes canonical owned source only to the
            # client. The worker and get_current_note must send only the range.
            selection_note = secrets.token_hex(12)
            selection_prefix, selection_suffix = "UNSELECTED_HTTP_PREFIX\r\n", "\r\nUNSELECTED_HTTP_SUFFIX"
            selection_body = selection_prefix + "😀授权片段" + selection_suffix
            api("/api2/save", {"noteId": selection_note, "notebookId": books[0]["NotebookId"], "isNew": True, "isMarkdown": True, "title": "Selected source", "content": selection_body, "tags": ""}, token)
            source = api("/api2/ai/current-note?noteId=" + selection_note, token=token)
            assert source["Note"]["content"] == selection_body
            assert source["contentDigest"] == hashlib.sha256(selection_body.encode()).hexdigest()
            assert request("/api2/ai/current-note?noteId=" + selection_note, token=other_token)[0] == 404
            selected_scope = {"notebookIds": [], "includeContent": False, "selection": {"usn": source["Note"]["usn"], "contentDigest": source["contentDigest"], "start": len(selection_prefix), "end": len(selection_prefix) + len("😀授权片段"), "mode": "replace"}}
            selection_session = api("/api2/ai/sessions", {"noteId": selection_note, "profileId": profile["id"], "profileVersion": profile["version"], "scope": selected_scope}, token)["Session"]
            assert request(f"/api2/ai/sessions/{selection_session['id']}/runs", {"requestId": secrets.token_hex(16), "message": "Selection bypass", "usn": source["Note"]["usn"], "includeContent": True}, token)[0] == 400
            selected_run = api(f"/api2/ai/sessions/{selection_session['id']}/runs", {"requestId": secrets.token_hex(16), "message": "SELECTION_HTTP_FIXTURE", "usn": source["Note"]["usn"], "includeContent": False}, token)["Run"]
            def selected_done():
                current = api(f"/api2/ai/runs/{selected_run['id']}", token=token)["Run"]
                assert current["status"] != "failed", current.get("error", "")
                return current if current["status"] == "awaiting_approval" else None
            selected_run = wait_until(selected_done)
            selected_result = selection_prefix + "替换后的片段" + selection_suffix
            assert selected_run["proposal"]["content"] == selected_result
            assert api("/api2/document", {"noteId": selection_note}, token)["Content"] == selection_body
            approved_selection = api(f"/api2/ai/runs/{selected_run['id']}/approve", {"digest": selected_run["proposalDigest"]}, token)["Run"]
            assert api("/api2/document", {"noteId": selection_note}, token)["Content"] == selected_result
            assert api("/api2/document", {"noteId": selection_note}, token)["BlockExternalMedia"] is True
            assert api(f"/api2/ai/runs/{selected_run['id']}/approve", {"digest": selected_run["proposalDigest"]}, token)["Run"]["resultUsn"] == approved_selection["resultUsn"]
            assert request("/api2/ai/sessions", {"noteId": selection_note, "profileId": profile["id"], "profileVersion": profile["version"], "scope": selected_scope}, token)[0] == 409
            api(f"/api2/ai/sessions/{selection_session['id']}", {}, token, "DELETE")
            # Exercise the real transfer planner/worker/approval/file service.
            # The explicit transfer grant goes through the same HTTP session
            # creation path used by clients; no SQL permission override.
            transfer_note, target_book = secrets.token_hex(12), secrets.token_hex(12)
            fixture_state["transfer_target"] = target_book
            api("/api2/save", {"noteId": transfer_note, "notebookId": books[0]["NotebookId"], "isNew": True, "isMarkdown": True, "title": "Transfer source", "content": "# Transfer source", "tags": "http-transfer"}, token)
            command(["docker", "exec", pg, "psql", "-U", "ai_test", "-d", "ai_test", "-v", "ON_ERROR_STOP=1", "-c", f"INSERT INTO notebooks(id,user_id,title) SELECT '{target_book}',user_id,'HTTP transfer target' FROM notes WHERE id='{transfer_note}'"])
            attachment_data = b"HTTP independent attachment fixture"
            original_attach = upload_attachment(transfer_note, attachment_data)
            transfer_body = ("# Transfer source\n[Report](/api2/attachments/download?attachId=" + original_attach + ")\n"
                             + "[Current](" + base + "/api2/attachments/download?attachId=" + original_attach + ")\n"
                             + "[Historical](https://old-notes.example:2443/api2/attachments/download?attachId=" + original_attach + ")\n"
                             + "[Foreign](https://foreign.example/api2/attachments/download?attachId=" + original_attach + ")\n")
            uploaded_document = api("/api2/document", {"noteId": transfer_note}, token)
            api("/api2/save", {"noteId": transfer_note, "notebookId": books[0]["NotebookId"], "isNew": False, "isMarkdown": True, "title": "Transfer source", "content": transfer_body, "tags": "http-transfer", "usn": uploaded_document["Note"]["Usn"]}, token)
            source_document = api("/api2/document", {"noteId": transfer_note}, token)
            transfer_session = api("/api2/ai/sessions", {"noteId": transfer_note, "profileId": profile["id"], "profileVersion": profile["version"], "scope": {"notebookIds": [books[0]["NotebookId"], target_book], "includeContent": False, "allowTransfers": True}}, token)["Session"]
            for operation in ("copy", "move"):
                task = api(f"/api2/ai/sessions/{transfer_session['id']}/runs", {"requestId": secrets.token_hex(16), "message": operation.upper() + "_HTTP_FIXTURE", "usn": source_document["Note"]["Usn"], "includeContent": False}, token)["Run"]
                def transfer_done():
                    current = api(f"/api2/ai/runs/{task['id']}", token=token)["Run"]
                    if current["status"] == "failed":
                        raise AssertionError("transfer fixture failed: " + current.get("error", ""))
                    return current if current["status"] == "awaiting_approval" else None
                task = wait_until(transfer_done)
                plan = task["proposal"]["transfer"]
                assert plan["operation"] == operation and plan["source"]["noteId"] == transfer_note and len(plan["attachments"]) == 1
                assert api("/api2/document", {"noteId": transfer_note}, token)["Note"]["NotebookId"] == books[0]["NotebookId"], "proposal moved without approval"
                assert request(f"/api2/ai/runs/{task['id']}/approve", {"digest": task["proposalDigest"]}, other_token)[0] == 404
                result = api(f"/api2/ai/runs/{task['id']}/approve", {"digest": task["proposalDigest"]}, token)["Run"]
                replay = api(f"/api2/ai/runs/{task['id']}/approve", {"digest": task["proposalDigest"]}, token)["Run"]
                assert result["resultNoteId"] == replay["resultNoteId"] == plan["resultNoteId"]
                assert result["resultUsn"] == replay["resultUsn"]
                actual = api("/api2/document", {"noteId": result["resultNoteId"]}, token)
                assert actual["Note"]["NotebookId"] == target_book
                file_id = plan["attachments"][0]["resultId"]
                assert (file_id != original_attach) == (operation == "copy")
                assert "download?attachId=" + file_id in actual["Content"]
                req = urllib.request.Request(base + "/api2/attachments/download?attachId=" + file_id, headers={"Authorization": "Bearer " + token})
                with opener.open(req, timeout=30) as response:
                    assert response.read() == attachment_data, "copied attachment is unreadable"
                if operation == "copy":
                    copied_file = file_id
                    copied_body = actual["Content"]
                    assert "[Current](/api2/attachments/download?attachId=" + file_id + ")" in copied_body
                    assert "[Historical](/api2/attachments/download?attachId=" + file_id + ")" in copied_body
                    assert "[Foreign](https://foreign.example/api2/attachments/download?attachId=" + original_attach + ")" in copied_body
                    assert source_document["Content"] == api("/api2/document", {"noteId": transfer_note}, token)["Content"]
                else:
                    assert actual["Note"]["CreatedTime"] == source_document["Note"]["CreatedTime"] and actual["Content"] == transfer_body
            api(f"/api2/ai/sessions/{transfer_session['id']}", {}, token, "DELETE")
            api("/api2/attachments/delete", {"attachId": original_attach}, token)
            # The existing attachment facade returns an empty body for a
            # missing file; preserve that contract rather than assuming JSON.
            with opener.open(urllib.request.Request(base + "/api2/attachments/download?attachId=" + original_attach, headers={"Authorization": "Bearer " + token}), timeout=30) as response:
                assert response.read() == b"", "deleted source attachment is still readable"
            for link in re.findall(r"\]\((/api2/attachments/download\?attachId=[a-f0-9]{24})\)", copied_body):
                with opener.open(urllib.request.Request(base + link, headers={"Authorization": "Bearer " + token}), timeout=30) as response:
                    assert response.read() == attachment_data, "source deletion damaged copied body link"
            rich_note = secrets.token_hex(12)
            rich_original = "<div class='keep'><p>Original rich text</p><strong>Keep formatting</strong></div>"
            rich_expected = rich_original.replace("Original rich text", "Reviewed &lt;literal&gt; &amp; text") + "<p>Appended paragraph</p>"
            rich_document = api("/api2/save", {"noteId":rich_note,"notebookId":books[0]["NotebookId"],"isNew":True,"isMarkdown":False,"title":"Rich HTTP source","content":rich_original,"tags":""},token)
            rich_session = api("/api2/ai/sessions", {"noteId":rich_note,"profileId":profile["id"],"profileVersion":profile["version"]},token)["Session"]
            rich_run = api(f"/api2/ai/sessions/{rich_session['id']}/runs", {"requestId":secrets.token_hex(16),"message":"RICH_HTTP_FIXTURE","usn":rich_document["Note"]["Usn"],"includeContent":True},token)["Run"]
            def rich_done():
                current = api(f"/api2/ai/runs/{rich_run['id']}",token=token)["Run"]
                if current["status"] == "failed":
                    raise AssertionError("rich text fixture failed: " + current.get("error", ""))
                return current if current["status"] == "awaiting_approval" else None
            rich_run = wait_until(rich_done)
            assert len(rich_run["proposal"]["richTextEdits"]) == 2 and len(rich_run["proposal"]["richTextChanges"]) == 2
            assert rich_run["proposal"]["content"] == rich_expected
            assert api("/api2/document", {"noteId":rich_note},token)["Content"] == rich_original
            rich_approved = api(f"/api2/ai/runs/{rich_run['id']}/approve", {"digest":rich_run["proposalDigest"]},token)["Run"]
            rich_result = api("/api2/document", {"noteId":rich_note},token)
            assert rich_result["Content"] == rich_expected and not rich_result["Note"]["IsMarkdown"] and rich_result["BlockExternalMedia"]
            assert api(f"/api2/ai/runs/{rich_run['id']}/approve", {"digest":rich_run["proposalDigest"]},token)["Run"]["resultUsn"] == rich_approved["resultUsn"]
            api(f"/api2/ai/sessions/{rich_session['id']}",{},token,"DELETE")
            handoff_style = "anthropic-messages" if api_style == "openai-chat" else "openai-chat"
            handoff_profile = api("/api2/ai/profiles", {"label":"HTTP handoff target","apiStyle":handoff_style,"model":"handoff-fixture","baseUrl":model_origin+"/v1","reasoning":"off" if handoff_style=="anthropic-messages" else "default","contextLimit":32768,"default":False,"apiKey":"fixture-model-key"},token)["Profile"]
            calls_before_handoff = len(captured)
            draft = api(f"/api2/ai/sessions/{session['id']}/handoff",token=token)["Handoff"]
            assert private_marker not in json.dumps(draft) and request(f"/api2/ai/sessions/{session['id']}/handoff",token=other_token)[0] == 404
            handoff_payload = {"noteId":note,"profileId":handoff_profile["id"],"profileVersion":handoff_profile["version"],"scope":draft["scope"],"handoff":{"sourceSessionId":session["id"],"digest":draft["digest"],"text":"USER_CONFIRMED_HANDOFF_HTTP","requestId":secrets.token_hex(12)}}
            carried = api("/api2/ai/sessions",handoff_payload,token)["Session"]
            assert api("/api2/ai/sessions",handoff_payload,token)["Session"]["id"] == carried["id"] and len(captured) == calls_before_handoff
            assert carried["handoff"]["includeContent"]
            handoff_run = api(f"/api2/ai/sessions/{carried['id']}/runs", {"requestId":secrets.token_hex(12),"message":"Continue the reviewed summary","usn":draft["usn"],"includeContent":True},token)["Run"]
            def handoff_done():
                current=api(f"/api2/ai/runs/{handoff_run['id']}",token=token)["Run"]
                if current["status"]=="failed": raise AssertionError("handoff fixture failed: "+current.get("error",""))
                return current if current["status"]=="completed" else None
            assert wait_until(handoff_done)["answer"] == "HANDOFF_CONFIRMED"
            if browser_test:
                assert api("/api2/share/addShareNote", {"noteId": shared_reference, "emails[0]": "admin", "perm": 0}, other_token, form=True)["admin"]["Ok"]
                browser_note = secrets.token_hex(12)
                api("/api2/save", {"noteId": browser_note, "notebookId": books[0]["NotebookId"], "isNew": True, "isMarkdown": True, "title": "Live browser source", "content": "# Live source", "tags": ""}, token)
                browser_rich = secrets.token_hex(12)
                api("/api2/save", {"noteId":browser_rich,"notebookId":books[0]["NotebookId"],"isNew":True,"isMarkdown":False,"title":"Browser rich source","content":rich_original,"tags":""},token)
                subprocess.run(["node", "tests/ai-harness-live.mjs"], cwd=root / "frontend", env={**env, "GEMSNOTE_AI_TEST_BASE": base, "GEMSNOTE_AI_TEST_TOKEN": token, "GEMSNOTE_AI_TEST_NOTE": browser_note}, check=True, timeout=120)
                if mcp_fixture:
                    mcp_note=secrets.token_hex(12)
                    api('/api2/save',{'noteId':mcp_note,'notebookId':books[0]['NotebookId'],'isNew':True,'isMarkdown':True,'title':'Live MCP source','content':'# Live MCP source','tags':''},token)
                    before=len(mcp_fixture.calls)
                    subprocess.run(['node','tests/mcp-live.mjs'],cwd=root/'frontend',env={**env,'GEMSNOTE_AI_TEST_BASE':base,'GEMSNOTE_AI_TEST_TOKEN':token,'GEMSNOTE_AI_TEST_NOTE':mcp_note},check=True,timeout=120)
                    assert len(mcp_fixture.calls)==before+1,'MCP browser flow replayed a business tool'
            if desktop_test:
                desktop_note, desktop_target = secrets.token_hex(12), secrets.token_hex(12)
                desktop_body = "# DESKTOP_AI_LIVE_" + secrets.token_hex(16)
                api("/api2/notebook/addNotebook", {"notebookId":desktop_target,"title":"Desktop live destination"}, other_token, form=True)
                api("/api2/save", {"noteId":desktop_note,"notebookId":shared_book,"isNew":True,"isMarkdown":True,"title":"Desktop live source","content":desktop_body,"tags":""}, other_token)
                desktop_rich = secrets.token_hex(12)
                api("/api2/save", {"noteId":desktop_rich,"notebookId":shared_book,"isNew":True,"isMarkdown":False,"title":"Desktop rich source","content":rich_original,"tags":""},other_token)
                manifest = temp / "desktop-ai.json"
                manifest.write_text(json.dumps({"Base":base,"Token":other_token,"UserID":other_id,"NoteID":desktop_note,"RichNoteID":desktop_rich,"InitialContent":desktop_body,"ModelURL":model_origin,"APIStyle":api_style,"ModelID":model_id,"Reasoning":reasoning,"Browser":desktop_browser,"MCPServiceID":fixture_state.get("mcp_service","")}))
                manifest.chmod(0o600)
                saved_target = fixture_state["transfer_target"]
                fixture_state["transfer_target"] = desktop_target
                try:
                    subprocess.run(["go","test","-race","-count=1","-timeout","180s","./webapi","-run","^TestAILiveServerBridgeAndSQLite$","-v"], cwd=root / "desktop-app", env={**env,"GEMSNOTE_AI_LIVE_MANIFEST":str(manifest)}, check=True, timeout=190)
                finally:
                    fixture_state["transfer_target"] = saved_target
            if native_test:
                native_user=secrets.token_hex(12);native_username="ai-native-"+secrets.token_hex(4)
                command(["docker","exec",pg,"psql","-U","ai_test","-d","ai_test","-v","ON_ERROR_STOP=1","-c",f"INSERT INTO users(id,email,username,pwd,verified,flag) VALUES('{native_user}','{native_username}@example.test','{native_username}','{fixture_password}',true,'A')"])
                native_token=api("/api2/auth/login",{"email":native_username,"pwd":"fixture-password"})["Token"]
                native_book=secrets.token_hex(12)
                api("/api2/notebook/addNotebook",{"notebookId":native_book,"title":"Native source book"},native_token,form=True)
                api("/api2/ai/profiles",{"label":"Native fixture","apiStyle":api_style,"model":model_id,"baseUrl":model_origin+"/v1","reasoning":reasoning,"contextLimit":32768,"default":True,"apiKey":"fixture-model-key"},native_token)
                native_note=secrets.token_hex(12);native_title="NATIVE_AI_"+secrets.token_hex(8)
                api("/api2/save",{"noteId":native_note,"notebookId":native_book,"isNew":True,"isMarkdown":True,"title":native_title,"content":"# Native original","tags":""},native_token)
                manifest=temp/"native-ai.json"
                manifest.write_text(json.dumps({"Base":base,"Token":native_token,"UserID":native_user,"NoteID":native_note,"Title":native_title,"Username":native_username,"Password":"fixture-password"}));manifest.chmod(0o600)
                native_process=subprocess.Popen([sys.executable,"tests/ai-native.py"],cwd=root/"desktop-app",env={**env,"GEMSNOTE_AI_LIVE_MANIFEST":str(manifest)},start_new_session=True)
                processes.append(native_process)
                try:
                    code=native_process.wait(timeout=240)
                    if code:raise subprocess.CalledProcessError(code,[sys.executable,"tests/ai-native.py"])
                finally:
                    try:os.killpg(native_process.pid,signal.SIGTERM)
                    except ProcessLookupError:pass
                    if native_process.poll() is None:
                        try:native_process.wait(timeout=10)
                        except subprocess.TimeoutExpired:
                            os.killpg(native_process.pid,signal.SIGKILL);native_process.wait()

            if mobile_test:
                mobile_user, mobile_book, mobile_target, mobile_note = [secrets.token_hex(12) for _ in range(4)]
                mobile_body = "# MOBILE_AI_LIVE_" + secrets.token_hex(16)
                command(["docker","exec",pg,"psql","-U","ai_test","-d","ai_test","-v","ON_ERROR_STOP=1","-c",f"INSERT INTO users(id,email,username,pwd,verified,flag) VALUES('{mobile_user}','ai-mobile@example.test','ai-mobile','{fixture_password}',true,'A')"])
                mobile_token = api("/api2/auth/login", {"email":"ai-mobile","pwd":"fixture-password"})["Token"]
                api("/api2/notebook/addNotebook", {"notebookId":mobile_book,"title":"Mobile live source book"}, mobile_token, form=True)
                api("/api2/notebook/addNotebook", {"notebookId":mobile_target,"title":"Mobile live destination"}, mobile_token, form=True)
                api("/api2/save", {"noteId":mobile_note,"notebookId":mobile_book,"isNew":True,"isMarkdown":True,"title":"Mobile live source","content":mobile_body,"tags":""}, mobile_token)
                mobile_rich = secrets.token_hex(12)
                api("/api2/save", {"noteId":mobile_rich,"notebookId":mobile_book,"isNew":True,"isMarkdown":False,"title":"Mobile rich source","content":rich_original,"tags":""},mobile_token)
                manifest = temp / "mobile-ai.json"
                manifest.write_text(json.dumps({"Base":base,"Token":mobile_token,"UserID":mobile_user,"NoteID":mobile_note,"RichNoteID":mobile_rich,"InitialContent":mobile_body,"ModelURL":model_origin,"APIStyle":api_style,"ModelID":model_id,"Reasoning":reasoning,"TargetID":mobile_target,"MCPServiceID":fixture_state.get("mcp_service","")}))
                manifest.chmod(0o600)
                saved_target = fixture_state["transfer_target"]
                fixture_state["transfer_target"] = mobile_target
                try:
                    subprocess.run([flutter,"test","--no-pub","test/live/ai_agent_test.dart","--reporter","expanded"],cwd=root / "mobile-app",env={**env,"GEMSNOTE_AI_LIVE_MANIFEST":str(manifest),"PUB_HOSTED_URL":"https://pub.flutter-io.cn","FLUTTER_STORAGE_BASE_URL":"https://storage.flutter-io.cn"},check=True,timeout=220)
                finally:
                    fixture_state["transfer_target"] = saved_target
            payload.update(requestId=secrets.token_hex(16), message="WAIT_FIXTURE", usn=saved["Note"]["Usn"])
            blocked = api(f"/api2/ai/sessions/{session['id']}/runs", payload, token)["Run"]
            wait_until(lambda: api(f"/api2/ai/runs/{blocked['id']}", token=token)["Run"]["status"] == "running")
            api(f"/api2/ai/runs/{blocked['id']}/cancel", {}, token)
            gate.set()
            assert api(f"/api2/ai/runs/{blocked['id']}", token=token)["Run"]["status"] == "cancelled"
            # Revoke one credential while keeping another credential of the
            # same account valid. An already-open stream must stop promptly.
            stream_token = api("/api2/auth/login", {"email": "admin", "pwd": "gemsnote"})["Token"]
            gate.clear()
            payload.update(requestId=secrets.token_hex(16), message="AUTH_WAIT_FIXTURE")
            auth_run = api(f"/api2/ai/sessions/{session['id']}/runs", payload, token)["Run"]
            wait_until(lambda: api(f"/api2/ai/runs/{auth_run['id']}", token=token)["Run"]["status"] == "running")
            auth_req = urllib.request.Request(base + f"/api2/ai/runs/{auth_run['id']}/events", headers={"Authorization": "Bearer " + stream_token})
            with opener.open(auth_req, timeout=10) as stream:
                api("/api2/logout", {}, stream_token)
                assert '"code":"NOTLOGIN"' in stream.read().decode(), "revoked credential kept receiving events"
            api(f"/api2/ai/runs/{auth_run['id']}/cancel", {}, token)
            gate.set()
            if adaptive:
                private_count = command(["docker", "exec", pg, "psql", "-U", "ai_test", "-d", "ai_test", "-tAc", "SELECT count(*) FROM ai_runs WHERE row_to_json(ai_runs)::text LIKE '%" + private_marker + "%' OR row_to_json(ai_runs)::text LIKE '%opaque-signature:%'"])
                assert private_count == "0", "private provider state was persisted in task records"
                private_summary_count=command(["docker","exec",pg,"psql","-U","ai_test","-d","ai_test","-tAc","SELECT count(*) FROM ai_session_handoffs WHERE summary LIKE '%"+private_marker+"%' OR summary LIKE '%opaque-signature:%'"])
                assert private_summary_count=="0", "private provider state leaked into a cross-model summary"

            stream_key = "gemsnote:ai:events:" + run["id"]
            assert command(["docker", "exec", redis, "redis-cli", "EXISTS", stream_key]) == "1"
            assert private_marker not in command(["docker", "exec", redis, "redis-cli", "XRANGE", stream_key, "-", "+"]), "private thinking leaked into Redis events"
            api(f"/api2/ai/sessions/{session['id']}", {}, token, "DELETE")
            assert request(f"/api2/ai/runs/{run['id']}", token=token)[0] == 404
            wait_until(lambda: command(["docker", "exec", redis, "redis-cli", "EXISTS", stream_key]) == "0")
            assert command(["docker", "exec", redis, "redis-cli", "EXISTS", "gemsnote:ai:events-deleted:" + run["id"]]) == "1"
            if fault_test:
                from ai_faults import run_faults
                run_faults(api=api,request=request,base=base,port=port,model_origin=model_origin,api_style=api_style,model_id=model_id,reasoning=reasoning,spawn_web=spawn_web,spawn_worker=spawn_worker,stop_process=stop_process,pause_process=pause_process,web_process=web_process,worker_process=worker_process,sql=lambda query:command(["docker","exec",pg,"psql","-U","ai_test","-d","ai_test","-v","ON_ERROR_STOP=1","-tAc",query]),redis=lambda *args:command(["docker","exec",redis,"redis-cli",*args]),redis_pause=lambda paused:subprocess.run(["docker","pause" if paused else "unpause",redis],check=True,stdout=subprocess.DEVNULL),wait_until=wait_until,opener=opener,captured=captured,fixture_state=fixture_state,env=env)
            assert request(f"/api2/ai/profiles/{profile['id']}", {"version": 1}, token, "DELETE")[0] == 409
            api(f"/api2/ai/profiles/{profile['id']}", {"version": profile["version"]}, token, "DELETE")
            assert any(body.get("stream") for body in captured)
            assert all(token not in json.dumps(body) and other_token not in json.dumps(body) for body in captured)
            print("AI real HTTP: auth/owner isolation, JSON CRUD, Legacy/API2 form saves/final USN/failure reporting, source-selection privacy/replacement, authorized cross-note and shared read-only tools/revocation, native model SSE, gzip exclusion, approval/history/USN, structured rich-text edits/format preservation, user-confirmed cross-protocol summary/idle confirmation, copy/move/independent attachment downloads, retries, cancellation, credential revocation and event cleanup passed")
    except Exception:
        for log in logs:
            if not log.closed:
                log.flush()
                log.seek(0)
                print(log.read()[-12000:])
        raise
    finally:
        gate.set()
        for process in reversed(processes):
            process.terminate()
            try:
                process.wait(timeout=10)
            except subprocess.TimeoutExpired:
                process.kill()
                process.wait()
        for name in reversed(containers):
            subprocess.run(["docker", "stop", name], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        if shared_files:
            for source in shared_files.values():
                if not source.exists():continue
                if source.parent!=temp or source.name not in ("shared-files","shared-upload") or not temp.name.startswith("gemsnote-ai-http-"):
                    raise AssertionError("refusing cleanup outside the owned temporary fixture")
                # Only the new bind-mounted test directories may contain UID
                # 10001 files. Grant cleanup rights inside that exact mount;
                # no config/credential directory or existing host data is used.
                subprocess.run(["docker","run","--rm","--network","none","--read-only","--user","0:0","--cap-drop","ALL","--cap-add","FOWNER","--mount",f"type=bind,src={source},dst=/fixture","--entrypoint","/bin/sh",image,"-c","chmod -R a+rwX /fixture"],check=True,stdout=subprocess.DEVNULL)
        if 'temp' in locals() and temp.exists():
            if temp.parent!=Path(tempfile.gettempdir()) or not temp.name.startswith("gemsnote-ai-http-"):
                raise AssertionError("refusing cleanup outside the owned temporary fixture")
            shutil.rmtree(temp)
        for log in logs:
            log.close()
        fixture.shutdown()
        fixture.server_close()
        if mcp_fixture:
            mcp_fixture.close()


if __name__ == "__main__":
    main()
