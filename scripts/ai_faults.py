"""Optional multi-process fault cases for test-ai.py's disposable fixture.

No existing address, user, database, credential or container is accepted.
The caller owns all processes; this module creates a separate temporary user.
"""
import base64
from concurrent.futures import ThreadPoolExecutor
import hashlib
import json
import secrets
import socket
import threading
import time
import urllib.request


def run_faults(*, api, request, base, port, model_origin, api_style, model_id,
               reasoning, spawn_web, spawn_worker, stop_process, pause_process,
               web_process, worker_process, sql, redis, redis_pause, wait_until,
               opener, captured, fixture_state, env):
    assert base.startswith("http://127.0.0.1:")
    with socket.socket() as available:
        available.bind(("127.0.0.1", 0))
        secondary_port = available.getsockname()[1]
    secondary = f"http://127.0.0.1:{secondary_port}"
    peer = spawn_web(secondary_port, "server-secondary")
    current_worker, current_web = worker_process, web_process
    paused_worker = redis_paused = False
    controls = fixture_state.setdefault("fault_controls", {})
    user_id = secrets.token_hex(12)
    username = "ai-fault-" + secrets.token_hex(4)
    password = "fault-password"
    sql(f"INSERT INTO users(id,email,username,pwd,verified,flag) VALUES('{user_id}','{username}@example.test','{username}','{hashlib.md5(password.encode()).hexdigest()}',true,'A')")
    try:
        wait_until(lambda: request("/api2/system/version", origin=secondary)[0] == 200)
        token = api("/api2/auth/login", {"email": username, "pwd": password})["Token"]
        book = secrets.token_hex(12)
        api("/api2/notebook/addNotebook", {"notebookId": book, "title": "Fault fixture"}, token, form=True)
        profile_data = {"label": "Fault fixture", "apiStyle": api_style, "model": model_id,
                        "baseUrl": model_origin + "/v1", "reasoning": reasoning,
                        "contextLimit": 32768, "default": True, "apiKey": "fixture-model-key"}
        profile = api("/api2/ai/profiles", profile_data, token)["Profile"]

        def document(note, origin=base):
            return api("/api2/document", {"noteId": note}, token, origin=origin)

        def new_note():
            note = secrets.token_hex(12)
            api("/api2/save", {"noteId": note, "notebookId": book, "isNew": True,
                              "isMarkdown": True, "title": "Fault original",
                              "content": "# Fault original", "tags": "fault-original"}, token)
            return note

        def session(note, selected=None):
            selected = selected or profile
            return api("/api2/ai/sessions", {"noteId": note, "profileId": selected["id"],
                                           "profileVersion": selected["version"]}, token)["Session"]["id"]

        def start(note, message="Fault fixture edit", selected=None, origin=base):
            sid = session(note, selected)
            return api(f"/api2/ai/sessions/{sid}/runs", {"requestId": secrets.token_hex(12),
                       "message": message, "usn": document(note)["Note"]["Usn"],
                       "includeContent": True}, token, origin=origin)["Run"]

        def state(run, origin=base):
            return api(f"/api2/ai/runs/{run['id']}", token=token, origin=origin)["Run"]

        def done(run, expected="awaiting_approval", origin=secondary, timeout=40):
            def ready():
                value = state(run, origin)
                if value["status"] in ("failed", "cancelled", "completed", "awaiting_approval"):
                    assert value["status"] == expected, (expected, value["status"], value.get("error"))
                    return value
            return wait_until(ready, timeout)

        def prepare_wait(note):
            message = "FAULT_WAIT:" + secrets.token_hex(12)
            controls[message] = {"entered": threading.Event(), "release": threading.Event()}
            value = start(note, message)
            wait_until(controls[message]["entered"].is_set)
            assert state(value)["status"] == "running"
            return value, message

        def cancel(run, origin=secondary):
            return api(f"/api2/ai/runs/{run['id']}/cancel", {}, token, origin=origin)["Run"]

        def stream(run, origin=base, cursor="0-0"):
            req = urllib.request.Request(origin + f"/api2/ai/runs/{run['id']}/events?cursor={cursor}",
                                         headers={"Authorization": "Bearer " + token})
            return opener.open(req, timeout=10)

        def history_count(note):
            return int(sql(f"SELECT COALESCE((SELECT jsonb_array_length(histories) FROM note_content_histories WHERE id='{note}'),0)"))

        # Kill a real worker in a provider request. Its five-minute lease is
        # allowed to expire on the actual clock while other fault cases run.
        crash_note = new_note()
        crashed, crash_message = prepare_wait(crash_note)
        lease_seconds = float(sql(f"SELECT EXTRACT(EPOCH FROM lease_until-now()) FROM ai_runs WHERE id='{crashed['id']}'"))
        lease_deadline = time.monotonic() + lease_seconds
        stop_process(current_worker, True)
        controls[crash_message]["drop"] = True
        controls[crash_message]["release"].set()
        current_worker = spawn_worker()
        wait_until(lambda: api("/api2/ai/capabilities", token=token)["AI"]["Available"])
        assert state(crashed)["status"] == "running"
        assert document(crash_note)["Content"] == "# Fault original"
        print("AI faults: actual worker crash observed; replacement started and original lease remains pinned", flush=True)

        # Two Web processes approving the same proposal may both report success,
        # but only one transaction/history/USN may be committed.
        note = new_note()
        pending = done(start(note))
        before = history_count(note)
        approve_path = f"/api2/ai/runs/{pending['id']}/approve"
        barrier = threading.Barrier(2)
        def approve(origin):
            barrier.wait(timeout=5)
            return api(approve_path, {"digest": pending["proposalDigest"]}, token, origin=origin)["Run"]
        with ThreadPoolExecutor(2) as pool:
            first, second = [future.result(timeout=20) for future in [pool.submit(approve, base), pool.submit(approve, secondary)]]
        assert first["resultUsn"] == second["resultUsn"] and first["resultNoteId"] == second["resultNoteId"] == note
        assert history_count(note) == before + 1
        assert document(note, secondary)["Content"] == "# AI HTTP body"

        # A cross-process stream must resume at the shared cursor, rather than
        # relying on the first Web process's memory.
        with stream(pending) as response:
            first_events = response.read().decode()
        ids = [line[4:] for line in first_events.splitlines() if line.startswith("id: ")]
        assert ids
        with stream(pending, secondary, ids[-1]) as response:
            resumed = response.read().decode()
        assert "event: snapshot" in resumed and "event: end" in resumed
        assert not any(line.startswith("id: ") for line in resumed.splitlines())

        # A real SQL failure must roll back metadata, body, history and result.
        note = new_note()
        pending = done(start(note))
        before_doc, before_history = document(note), history_count(note)
        function = "ai_fault_" + secrets.token_hex(6)
        sql(f"CREATE FUNCTION {function}() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.id='{note}' THEN RAISE EXCEPTION 'isolated fixture failure'; END IF; RETURN NEW; END $$; CREATE TRIGGER {function} BEFORE UPDATE ON note_contents FOR EACH ROW EXECUTE FUNCTION {function}()")
        try:
            status, failure = request(f"/api2/ai/runs/{pending['id']}/approve", {"digest": pending["proposalDigest"]}, token, origin=secondary)
            assert status == 500 and failure["Ok"] is False
            assert document(note) == before_doc and history_count(note) == before_history
            assert state(pending)["proposalStatus"] == "pending"
        finally:
            sql(f"DROP TRIGGER IF EXISTS {function} ON note_contents; DROP FUNCTION IF EXISTS {function}()")
        api(f"/api2/ai/runs/{pending['id']}/approve", {"digest": pending["proposalDigest"]}, token, origin=secondary)
        assert history_count(note) == before_history + 1

        # Ordinary saves race the AI transaction across separate Web processes.
        for _ in range(3):
            note = new_note()
            pending = done(start(note))
            source = document(note)
            barrier = threading.Barrier(2)
            def ordinary():
                barrier.wait(timeout=5)
                return request("/api2/save", {"noteId": note, "notebookId": book,
                               "isNew": False, "isMarkdown": True, "title": "Ordinary winner",
                               "content": "# Ordinary winner", "tags": "ordinary-winner",
                               "usn": source["Note"]["Usn"]}, token, origin=secondary)
            def ai_write():
                barrier.wait(timeout=5)
                return request(f"/api2/ai/runs/{pending['id']}/approve", {"digest": pending["proposalDigest"]}, token)
            with ThreadPoolExecutor(2) as pool:
                regular, generated = [future.result(timeout=20) for future in [pool.submit(ordinary), pool.submit(ai_write)]]
            regular_ok = regular[0] == 200 and regular[1].get("Ok") is not False
            generated_ok = generated[0] == 200 and generated[1].get("Ok") is not False
            assert regular_ok != generated_ok, (regular[0], generated[0])
            result = document(note)
            assert result["Content"] == ("# Ordinary winner" if regular_ok else "# AI HTTP body")
            assert result["Note"]["Title"] == ("Ordinary winner" if regular_ok else "AI HTTP title")
            if regular_ok:
                cancel(pending)
        print("AI faults: cross-Web duplicate approval, SSE cursor, SQL rollback and ordinary-save races passed", flush=True)

        # HTTP failures/truncated streams cannot become successful proposals or
        # leak provider response bodies. Paid calls are never silently retried.
        for marker, expected in (("FAULT_PROVIDER_503:", "aiProviderUnavailable"), ("FAULT_TRUNCATED:", "aiInvalidProviderResponse")):
            note = new_note()
            message = marker + secrets.token_hex(12)
            failed = done(start(note, message), "failed")
            assert failed["error"] == expected and failed.get("proposal") is None
            assert "MODEL_SENSITIVE_ERROR" not in json.dumps(failed) and "fixture-model-key" not in json.dumps(failed)
            assert sum(body["messages"][-1].get("content") == message for body in captured) == 1
            assert document(note)["Content"] == "# Fault original"

        # Global stream admission and cross-Web cancellation use shared Redis/
        # PostgreSQL, including releasing a slot when a client disconnects.
        note = new_note()
        waiting, message = prepare_wait(note)
        streams = []
        try:
            for index in range(8):
                response = stream(waiting, base if index % 2 else secondary)
                streams.append(response)
                while True:
                    line = response.readline()
                    assert line, "stream ended before the initial snapshot"
                    if line.decode().startswith("event: snapshot"):
                        break
            status, failure = request(f"/api2/ai/runs/{waiting['id']}/events", token=token, origin=secondary)
            assert status == 429 and failure["Msg"] == "aiTaskLimit"
            for response in streams:
                response.close()
            streams.clear()
            # Re-open after disconnect: the global lease must be released.
            def reopen():
                try:
                    return stream(waiting)
                except Exception as error:
                    if getattr(error, "code", None) == 429:
                        return None
                    raise
            response = wait_until(reopen, 10)
            streams.append(response)
            cancel(waiting, secondary)
            terminal = response.read().decode()
            assert '"status":"cancelled"' in terminal and "event: end" in terminal
            assert document(note)["Content"] == "# Fault original"
        finally:
            for response in streams:
                response.close()
            controls[message]["drop"] = True
            controls[message]["release"].set()

        # Stop Redis itself, not a mock transport. No new task row may survive.
        note = new_note()
        sid = session(note)
        payload = {"requestId": secrets.token_hex(12), "message": "After Redis recovery",
                   "usn": document(note)["Note"]["Usn"], "includeContent": True}
        before = sql(f"SELECT count(*) FROM ai_runs WHERE session_id='{sid}'")
        redis_pause(True)
        redis_paused = True
        try:
            status, failure = request(f"/api2/ai/sessions/{sid}/runs", payload, token, origin=secondary)
            assert status == 503 and failure["Msg"] == "aiUnavailable"
            assert sql(f"SELECT count(*) FROM ai_runs WHERE session_id='{sid}'") == before
        finally:
            redis_pause(False)
            redis_paused = False
        wait_until(lambda: api("/api2/ai/capabilities", token=token)["AI"]["Available"])
        recovered = api(f"/api2/ai/sessions/{sid}/runs", payload, token, origin=secondary)["Run"]
        recovered = done(recovered)
        cancel(recovered)

        # Freeze a live worker before the request: the DB outbox must retain a
        # queued task even though no consumer is currently scheduling it.
        pause_process(current_worker, True)
        paused_worker = True
        try:
            note = new_note()
            queued = start(note)
            assert state(queued, secondary)["status"] == "queued"
            assert sql(f"SELECT status FROM ai_runs WHERE id='{queued['id']}'") == "queued"
        finally:
            pause_process(current_worker, False)
            paused_worker = False
        cancel(done(queued))
        print("AI faults: provider 503/truncation, global stream leases, cancellation, Redis outage and durable outbox passed", flush=True)

        # Exercise parallel admission against both Web processes with the
        # worker frozen: accepted tasks must fit the account's active budget,
        # and rejected requests must not leave rows or reach the provider.
        cases=[]
        for _ in range(12):
            note=new_note();cases.append((session(note),document(note)["Note"]["Usn"]))
        existing=int(sql(f"SELECT count(*) FROM ai_runs WHERE user_id='{user_id}' AND status IN ('queued','running','awaiting_approval')"))
        pause_process(current_worker,True);paused_worker=True
        try:
            def submit(item):
                index,(sid,usn)=item
                return sid,request(f"/api2/ai/sessions/{sid}/runs",{"requestId":secrets.token_hex(12),"message":"Admission pressure fixture","usn":usn,"includeContent":True},token,origin=base if index%2 else secondary)
            with ThreadPoolExecutor(12) as pool:admissions=list(pool.map(submit,enumerate(cases)))
            accepted=[]
            for sid,(status,value) in admissions:
                if status==200:
                    assert value["Ok"];accepted.append(value["Run"])
                else:
                    assert status==429 and value["Msg"]=="aiTaskLimit"
                    assert sql(f"SELECT count(*) FROM ai_runs WHERE session_id='{sid}'")=="0"
            assert len(accepted)==3-existing
            assert int(sql(f"SELECT count(*) FROM ai_runs WHERE user_id='{user_id}' AND status IN ('queued','running','awaiting_approval')"))==3
            for run in accepted:cancel(run)
            assert not any(body["messages"][-1].get("content")=="Admission pressure fixture" for body in captured)
        finally:
            pause_process(current_worker,False);paused_worker=False
        print("AI faults: parallel two-Web admission stayed within the active budget and rejected requests left no task rows",flush=True)

        # Restart both Web instances and the worker with a rotating keyring.
        # Old ciphertext must still decrypt; new ciphertext must use v2.
        keys = json.loads(env["GEMSNOTE_AI_KEYS"])
        keys["test-v2"] = base64.b64encode(secrets.token_bytes(32)).decode()
        rotated = {"GEMSNOTE_AI_KEYS": json.dumps(keys), "GEMSNOTE_AI_ACTIVE_KEY": "test-v2"}
        stop_process(peer)
        peer = spawn_web(secondary_port, "server-secondary", rotated)
        stop_process(current_web)
        current_web = spawn_web(port, "server", rotated)
        stop_process(current_worker)
        current_worker = spawn_worker(rotated)
        wait_until(lambda: request("/api2/system/version")[0] == 200)
        wait_until(lambda: request("/api2/system/version", origin=secondary)[0] == 200)
        wait_until(lambda: api("/api2/ai/capabilities", token=token)["AI"]["Available"])
        note = new_note()
        cancel(done(start(note)))
        v2_profile = api("/api2/ai/profiles", {**profile_data, "label": "Rotated v2", "default": False}, token, origin=secondary)["Profile"]
        assert sql(f"SELECT split_part(encrypted_key,'.',1) FROM ai_profiles WHERE id='{v2_profile['id']}'") == "test-v2"
        note = new_note()
        cancel(done(start(note, selected=v2_profile)))
        # Removing a still-required key is not treated as an empty credential
        # or a reason to call the model with the wrong profile's key.
        stop_process(current_worker)
        current_worker = spawn_worker({"GEMSNOTE_AI_KEYS": json.dumps({"test-v2": keys["test-v2"]}), "GEMSNOTE_AI_ACTIVE_KEY": "test-v2"})
        wait_until(lambda: api("/api2/ai/capabilities", token=token)["AI"]["Available"])
        note = new_note()
        failed = done(start(note, "Missing old key fixture"), "failed")
        assert failed["error"] == "aiCredentialsUnavailable"
        assert not any(body["messages"][-1].get("content") == "Missing old key fixture" for body in captured)
        stop_process(current_worker)
        current_worker = spawn_worker(rotated)
        wait_until(lambda: api("/api2/ai/capabilities", token=token)["AI"]["Available"])
        print("AI faults: actual Web/worker keyring rotation, old/new ciphertext and missing-key refusal passed", flush=True)

        # The real lease may still have time left. Do not alter it in SQL: a
        # replacement worker must interrupt it, never replay the paid request.
        remaining = max(0, int(lease_deadline - time.monotonic()))
        print(f"AI faults: waiting for original execution lease on the real clock (about {remaining}s remaining)", flush=True)
        interrupted = done(crashed, "failed", timeout=max(20, remaining + 20))
        assert interrupted["error"] == "aiTaskInterrupted"
        assert sum(body["messages"][-1].get("content") == crash_message for body in captured) == 1
        assert document(crash_note)["Content"] == "# Fault original"
        assert interrupted.get("proposal") is None and interrupted["resultUsn"] == 0
        print("AI faults: real crash lease expired, no provider replay and no note write; all multi-process cases passed", flush=True)
    finally:
        for control in controls.values():
            control["drop"] = True
            control["release"].set()
        if redis_paused:
            redis_pause(False)
        if paused_worker:
            pause_process(current_worker, False)
        stop_process(peer)
