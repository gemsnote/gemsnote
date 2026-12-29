import { describe, it, expect, vi } from "vitest";
import { AIHarness, type HarnessMessage, type HarnessUI, type NoteDocument } from "./aiHarness";
const id = "507f1f77bcf86cd799439011",
  other = "507f1f77bcf86cd799439012";
const doc = (): NoteDocument => ({
  Note: {
    NoteId: id,
    NotebookId: other,
    Title: "Title",
    Tags: [],
    Usn: 1,
    IsMarkdown: true,
  },
  Content: "original",
  Writable: true,
});
function fixture() {
  let stored = doc(),
    round = 0;
  const call = (name: string, args: unknown) => ({
    id: "tool-" + ++round,
    type: "function",
    function: { name, arguments: JSON.stringify(args) },
  });
  const replies = [
    call("read_note", { noteId: id }),
    call("edit_note", { noteId: id, oldText: "original", newText: "updated" }),
  ];
  const request = vi.fn(async (path: string): Promise<any> => {
    if (path === "/ai/proxy")
      return {
        Result: {
          message: {
            role: "assistant",
            content: "",
            tool_calls: replies.length ? [replies.shift()] : [],
          },
        },
      };
    if (path === "/web/document") return structuredClone(stored);
    throw new Error(path);
  });
  const ui: HarnessUI = {
    authorize: vi.fn(async () => true),
    review: vi.fn(async () => true),
    beforeWrite: vi.fn(async () => {}),
    changed: vi.fn(async () => {}),
    status: vi.fn(),
    message: vi.fn(),
    save: vi.fn(async (payload) => {
      stored = {
        ...stored,
        BlockExternalMedia: true,
        Content: String(payload.content),
        Note: { ...stored.Note, Usn: 2 },
      };
      return structuredClone(stored);
    }),
  };
  return {
    request,
    ui,
    replies,
    call,
    get stored() {
      return stored;
    },
  };
}
describe("client agent harness", () => {
  it('runs beyond eight model requests and keeps a single server run ID for the user task',async()=>{
    const f=fixture();f.replies.splice(0,2,...Array.from({length:12},(_,start)=>f.call('read_note',{noteId:id,start,count:1})));
    const payloads:any[]=[];const request=async(path:string,params?:any,options?:any):Promise<any>=>{if(path==='/ai/proxy')payloads.push(structuredClone(params));return (f.request as any)(path,params,options)};
    await new AIHarness(request,id,f.ui,()=> 'full').run('Read repeatedly',{id,version:1},new AbortController().signal,{id});
    expect(payloads).toHaveLength(13);expect(new Set(payloads.map(p=>p.runId)).size).toBe(1);expect(payloads[0].runId).toMatch(/^[a-f\d]{24}$/);
  });
  it("reports the next offset so the model can continue after a duplicate read", async () => {
    const f = fixture(), agent = new AIHarness(f.request, id, f.ui, () => "full");
    f.replies.splice(0, 2,
      f.call("read_note", {count: 4}),
      f.call("read_note", {noteId: id.toUpperCase(), start: 0, count: 4}),
      f.call("read_note", {start: 4}),
    );
    await agent.run("Read", {id, version: 1}, new AbortController().signal, {id});
    const pages = agent.messages.filter(item => item.role === "tool").map(item => JSON.parse(item.content));
    expect(pages[0]).toMatchObject({content: "orig", next: 4});
    expect(pages[1]).toMatchObject({error: "aiRepeatedNoteRead", next: 4, total: 8});
    expect(pages[1]).not.toHaveProperty("content");
    expect(pages[2]).toMatchObject({content: "inal", next: null});
    expect(vi.mocked(f.ui.status).mock.calls.filter(([status]) => status === "read_note")).toHaveLength(2);
  });
  it("stops when the model ignores the duplicate-read result and requests the same page again", async () => {
    const f = fixture(), agent = new AIHarness(f.request, id, f.ui, () => "full");
    f.replies.splice(0, 2, f.call("read_note", {}), f.call("read_note", {noteId: id.toUpperCase(), start: 0, count: 8000}), f.call("read_note", {}));
    await expect(agent.run("Read", {id, version: 1}, new AbortController().signal, {id})).rejects.toThrow("aiRepeatedNoteRead");
    expect(f.request.mock.calls.filter(([path]) => path === "/ai/proxy")).toHaveLength(3);
    expect(vi.mocked(f.ui.status).mock.calls.filter(([status]) => status === "read_note")).toHaveLength(1);
    expect(JSON.parse(agent.messages.at(-1)!.content)).toMatchObject({error: "aiRepeatedNoteRead", next: null, total: 8});
  });
  it("uses the shortened page offset when server compaction pages a read result", async () => {
    const f = fixture(), agent = new AIHarness(f.request, id, f.ui, () => "full");
    f.replies.splice(0, 2, f.call("read_note", {}), f.call("read_note", {}));
    let round = 0;
    f.ui.proxy = vi.fn(async payload => {
      const response = await f.request("/ai/proxy");
      if (++round === 2) {
        const history = (payload.messages as HarnessMessage[]).map(item =>
          item.role === "tool" ? {
            ...item, content: JSON.stringify({content: "orig", next: 4, contextLimited: true}),
          } : item,
        );
        Object.assign(response.Result, {compacted: true, history});
      }
      return response;
    });
    await agent.run("Read", {id, version: 1}, new AbortController().signal, {id});
    const duplicate = agent.messages.filter(item => item.role === "tool").at(-1)!;
    expect(JSON.parse(duplicate.content)).toMatchObject({error: "aiRepeatedNoteRead", next: 4, total: 8});
  });
  it('replaces only model history after server compression and restores its replay offset',async()=>{
    const f=fixture(),agent=new AIHarness(f.request,id,f.ui,()=> 'full');
    agent.messages.push({role:'system',content:'Rules'},{role:'user',content:'Old request 1'},{role:'assistant',content:'Old answer'},{role:'user',content:'Old request 2'});
    f.request.mockImplementation(async(path:string):Promise<any>=>{
      if(path==='/web/document')return doc();
      if(path==='/ai/proxy')return {Result:{compacted:true,history:[{role:'system',content:'Rules'},{role:'user',content:'Earlier memory',memory:true,memoryScope:'priorTurns'},{role:'user',content:'Current request'}],message:{role:'assistant',content:'Done'}}};
      throw new Error(path);
    });
    await agent.run('Current request',{id,version:1},new AbortController().signal,{id});
    expect(agent.compactedTurns).toBe(2);expect(agent.messages.map(m=>m.content)).toEqual(['Rules','Earlier memory','Current request','Done']);
    expect(()=>agent.rewindToUser(0)).toThrow('aiHistoryCompacted');
    const restored=new AIHarness(f.request,id,f.ui,()=> 'full',JSON.parse(JSON.stringify(agent.snapshot())));
    expect(restored.rewindToUser(2)).toBe(true);expect(restored.messages.map(m=>m.content)).toEqual(['Rules','Earlier memory']);
  });
  it('updates the default note and system context without losing conversation history',async()=>{
    const f=fixture();f.replies.splice(0);const agent=new AIHarness(f.request,id,f.ui,()=> 'full');
    await agent.run('First',{id,version:1},new AbortController().signal,{id,title:'First'});
    agent.setCurrentNote(other);f.replies.push(f.call('read_note',{}));
    f.request.mockImplementation(async(path:string,params?:any):Promise<any>=>{
      if(path==='/web/document')return {...doc(),Note:{...doc().Note,NoteId:params.noteId}};
      if(path==='/ai/proxy')return {Result:{message:{role:'assistant',content:'',tool_calls:f.replies.length?[f.replies.shift()]:[]}}};
      throw new Error(path);
    });
    await agent.run('Second',{id,version:1},new AbortController().signal,{id:other,title:'Second'});
    expect(agent.messages[0].content).toContain(`"currentNote":{"noteId":"${other}","title":"Second"}`);
    expect(agent.messages.filter(m=>m.role==='user').map(m=>m.content)).toEqual(['First','Second']);
    expect(f.request).toHaveBeenCalledWith('/web/document',{noteId:other},expect.anything());
  });
  it("continues a restored conversation with a different model and keeps neutral tool history", async () => {
    const f = fixture();
    const tool = f.call("read_note", { noteId: id });
    const requests: { profileId: string; conversationId: string; messages: HarnessMessage[] }[] = [];
    f.ui.proxy = async (payload) => {
      const request = JSON.parse(JSON.stringify(payload)) as (typeof requests)[number];
      requests.push(request);
      return {
        Result: {
          message: requests.length === 1
            ? { role: "assistant", content: "", tool_calls: [tool], state: "first-model-tool-state" }
            : { role: "assistant", content: "Answer " + requests.length, state: request.profileId === id ? "first-model-state" : "second-model-state" },
        },
      };
    };
    const signal = new AbortController().signal;
    const agent = new AIHarness(f.request, id, f.ui, () => "full");
    await agent.run("First request", { id, version: 1 }, signal, { id });
    expect(requests[1].messages).toContainEqual(expect.objectContaining({ state: "first-model-tool-state" }));

    const snapshot = JSON.parse(JSON.stringify(agent.snapshot()));
    delete snapshot.continuationProfile;
    const restored = new AIHarness(f.request, id, f.ui, () => "full", snapshot, id);
    await restored.run("Follow-up", { id: other, version: 1 }, signal, { id });
    const switched = requests[2];
    expect(switched.profileId).toBe(other);
    expect(switched.conversationId).toBe(agent.conversationId);
    expect(switched.messages.slice(1).map(({ role }) => role)).toEqual(["user", "assistant", "tool", "assistant", "user"]);
    expect(switched.messages).toContainEqual(expect.objectContaining({ role: "tool", tool_call_id: tool.id, content: expect.stringContaining("original") }));
    expect(switched.messages.some(({ state }) => state !== undefined)).toBe(false);

    const resumed = new AIHarness(f.request, id, f.ui, () => "full", JSON.parse(JSON.stringify(restored.snapshot())), other);
    await resumed.run("Same model", { id: other, version: 1 }, signal, { id });
    expect(requests[3].messages).toContainEqual(expect.objectContaining({ state: "second-model-state" }));
    await resumed.run("Updated model", { id: other, version: 2 }, signal, { id });
    expect(requests[4].messages.some(({ state }) => state !== undefined)).toBe(false);
    expect(requests.every((request) => request.conversationId === agent.conversationId)).toBe(true);
  });
  it('checks a note made private before exposing its workspace title',async()=>{
    const f=fixture();f.stored.AIPrivate=true;f.ui.authorize=vi.fn(async()=>false);
    await expect(new AIHarness(f.request,id,f.ui,()=> 'full').run('Read',{id,version:1},new AbortController().signal,{id,private:false})).rejects.toThrow('permissionDenied');
    expect(f.request.mock.calls.some(c=>c[0]==='/ai/proxy')).toBe(false);
  });
  it("asks separately for private metadata and every private body read even in full mode", async () => {
    const f = fixture();
    f.stored.AIPrivate = true;
    const agent = new AIHarness(f.request, id, f.ui, () => "full");
    await agent.run("read", { id, version: 1 }, new AbortController().signal, {
      id, private: true,
    });
    expect(f.ui.authorize).toHaveBeenCalledWith(`private:${id}`, true);
    expect((f.ui.authorize as ReturnType<typeof vi.fn>).mock.calls.filter(c => c[0] === `private:${id}`).length).toBeGreaterThanOrEqual(2);
    const first = (f.ui.authorize as ReturnType<typeof vi.fn>).mock.calls.length;
    await agent.run("again", { id: other, version: 1 }, new AbortController().signal, {
      id, private: true,
    });
    expect((f.ui.authorize as ReturnType<typeof vi.fn>).mock.calls.length).toBeGreaterThan(first);
  });
  it("does not call the model if private access is denied", async () => {
    const f = fixture();
    f.ui.authorize = vi.fn(async () => false);
    const agent = new AIHarness(f.request, id, f.ui, () => "full");
    await expect(agent.run("read", { id, version: 1 }, new AbortController().signal, {
      id, private: true,
    })).rejects.toThrow("permissionDenied");
    expect(f.request).not.toHaveBeenCalled();
  });
  it("replays a sent user turn without retaining later tool results or stale reads", async () => {
    const f = fixture();
    const agent = new AIHarness(f.request, id, f.ui, () => "full");
    await agent.run("first", { id, version: 1 }, new AbortController().signal, {
      id,
    });
    expect(agent.messages.some((m) => m.role === "tool")).toBe(true);
    expect(agent.rewindToUser(0)).toBe(true);
    expect(agent.messages.map((m) => m.role)).toEqual(["system"]);
    expect(agent.rewindToUser(0)).toBe(false);
    expect(f.stored.Content).toBe("updated");
  });
  it("sends earlier history only when editing a turn with scoped or legacy summaries", async () => {
    const f = fixture();
    const agent = new AIHarness(f.request, id, f.ui, () => "read");
    f.replies.splice(0);
    f.ui.proxy = async (payload) => {
      const messages = payload?.messages as HarnessMessage[];
      expect(messages.slice(1).map(message => message.content)).toEqual([
        "Earlier memory", "Earlier question", "Earlier answer", "Edited request",
      ]);
      return {Result: {message: {role: "assistant", content: "New answer"}}};
    };
    agent.messages.push(
      {role: "system", content: "Rules"},
      {role: "user", content: "Earlier memory", memory: true, memoryScope: "priorTurns"},
      {role: "user", content: "Earlier question"},
      {role: "assistant", content: "Earlier answer"},
      {role: "user", content: "Legacy mixed memory", memory: true},
      {role: "user", content: "Original request"},
      {role: "user", content: "Original turn summary", memory: true, memoryScope: "currentTurn"},
      {role: "assistant", content: "Original answer"},
    );
    expect(agent.rewindToUser(1)).toBe(true);
    await agent.run("Edited request", {id, version: 1}, new AbortController().signal, {id});
    expect(agent.messages.at(-1)?.content).toBe("New answer");
  });
  it("restores missing earlier text after discarding an ambiguous summary on edit", async () => {
    const f = fixture();
    const agent = new AIHarness(f.request, id, f.ui, () => "read");
    agent.compactedTurns = 1;
    agent.messages.push(
      {role: "system", content: "Rules"},
      {role: "user", content: "Legacy mixed memory", memory: true},
      {role: "user", content: "Original request"},
      {role: "assistant", content: "Original answer"},
    );
    expect(agent.rewindToUser(1)).toBe(true);
    agent.prepareDialogueHistory([
      {role: "user", text: "Earlier question"},
      {role: "mcp", text: "MCP status"},
      {role: "assistant", text: "Earlier answer"},
    ]);
    f.ui.proxy = async (payload) => {
      const messages = payload?.messages as HarnessMessage[];
      expect(messages.slice(1).map(message => message.content)).toEqual([
        "Earlier question", "Earlier answer", "Edited request",
      ]);
      return {Result: {message: {role: "assistant", content: "New answer"}}};
    };
    await agent.run("Edited request", {id, version: 1}, new AbortController().signal, {id});
    expect(agent.compactedTurns).toBe(0);
  });
  it("starts the next turn with saved dialogue and a dialogue-only summary", async () => {
    const f = fixture(), agent = new AIHarness(f.request, id, f.ui, () => "read");
    agent.compactedTurns = 1;
    agent.messages.push(
      {role: "user", content: "Earlier summary", memory: true, memoryScope: "priorDialogue"},
      {role: "user", content: "Last question"},
      {role: "user", content: "Tool summary", memory: true, memoryScope: "currentTurn"},
      {role: "assistant", content: "", tool_calls: [f.call("read_note", {})]},
      {role: "tool", tool_call_id: "tool-3", content: "Raw note result"},
    );
    agent.prepareDialogueHistory([
      {role: "user", text: "Earlier question"},
      {role: "assistant", text: "Earlier answer"},
      {role: "user", text: "Last question"},
      {role: "mcp", text: "Tool status"},
      {role: "assistant", text: "Last answer"},
    ]);
    f.ui.proxy = async (payload) => {
      const messages = payload?.messages as HarnessMessage[];
      expect(messages.slice(1).map(({role, content}) => ({role, content}))).toEqual([
        {role: "user", content: "Earlier summary"},
        {role: "user", content: "Last question"},
        {role: "assistant", content: "Last answer"},
        {role: "user", content: "Next question"},
      ]);
      expect(messages.some(message => message.tool_calls || message.state)).toBe(false);
      return {Result: {message: {role: "assistant", content: "Next answer"}}};
    };
    await agent.run("Next question", {id, version: 1}, new AbortController().signal, {id});
  });
  it("edits notes whose older metadata contains null tags", async () => {
    const f = fixture();
    f.stored.Note.Tags = null as unknown as string[];
    await new AIHarness(f.request, id, f.ui, () => "full").run(
      "edit",
      { id, version: 1 },
      new AbortController().signal,
      { id },
    );
    expect(f.ui.save).toHaveBeenCalledWith(
      expect.objectContaining({ tags: "" }),
      expect.any(AbortSignal),
    );
  });
  it.each(["Title", "NotebookId", "IsMarkdown", "Tags"] as const)(
    "does not overwrite a local %s change without a USN change",
    async (field) => {
      const f = fixture();
      f.ui.review = vi.fn(async () => {
        Object.assign(f.stored.Note, {
          [field]: field === "Tags" ? ["local"] : field === "IsMarkdown" ? false : "changed",
        });
        return true;
      });
      await new AIHarness(f.request, id, f.ui, () => "full").run(
        "edit", { id, version: 1 }, new AbortController().signal, { id },
      );
      expect(f.ui.save).not.toHaveBeenCalled();
      expect(f.stored.Content).toBe("original");
      expect(f.request.mock.calls.some((call) => call[0] === "/ai/proxy")).toBe(true);
    },
  );
  it("retries a partial metadata commit only when the original body is unchanged", async () => {
    const f = fixture(),
      save = f.ui.save;
    let attempts = 0;
    f.ui.save = vi.fn(async (payload, signal) => {
      if (attempts++ === 0) {
        f.stored.Note.Usn = 2;
        f.stored.BlockExternalMedia = true;
        throw new Error("saveFailed");
      }
      expect(payload.usn).toBe(2);
      return save(payload, signal);
    });
    const agent = new AIHarness(f.request, id, f.ui, () => "full");
    await expect(
      agent.run("edit", { id, version: 1 }, new AbortController().signal, {
        id,
      }),
    ).rejects.toThrow("aiWriteUncertain");
    await agent.recoverWrite(true, new AbortController().signal);
    expect(agent.pendingWrite).toBeUndefined();
    expect(f.stored.Content).toBe("updated");
  });
  it("pauses after a lost save response and reconciles without another write or model request", async () => {
    const f = fixture(),
      save = f.ui.save;
    f.ui.save = vi.fn(async (payload, signal) => {
      await save(payload, signal);
      throw new Error("networkUnavailable");
    });
    const agent = new AIHarness(f.request, id, f.ui, () => "full");
    await expect(
      agent.run("edit", { id, version: 1 }, new AbortController().signal, {
        id,
      }),
    ).rejects.toThrow("aiWriteUncertain");
    expect(agent.pendingWrite?.payload.noteId).toBe(id);
    expect(
      f.request.mock.calls.filter((call) => call[0] === "/ai/proxy"),
    ).toHaveLength(2);
    await agent.recoverWrite(false, new AbortController().signal);
    expect(agent.pendingWrite).toBeUndefined();
    expect(f.ui.save).toHaveBeenCalledOnce();
    expect(agent.changes).toHaveLength(1);
    expect(agent.messages.at(-1)?.content).toContain('"saved":true');
  });
  it("reads current content only through tools, reviews edits and uses the normal save callback", async () => {
    const f = fixture(),
      agent = new AIHarness(f.request, id, f.ui, () => "full");
    await agent.run("edit", { id, version: 1 }, new AbortController().signal, {
      id,
      title: "Title",
    });
    expect(f.ui.authorize).not.toHaveBeenCalled();
    expect(f.ui.review).toHaveBeenCalledOnce();
    expect(f.ui.save).toHaveBeenCalledOnce();
    expect(f.stored.Content).toBe("updated");
    expect(agent.changes[0].before.Content).toBe("original");
    const first = f.request.mock.calls.find((c) => c[0] === "/ai/proxy");
    expect(first).toBeTruthy();
  });
  it("a denied edit never saves and resumes with a valid tool result", async () => {
    const f = fixture();
    f.ui.review = vi.fn(async () => false);
    const agent = new AIHarness(f.request, id, f.ui, () => "ask");
    await agent.run("edit", { id, version: 1 }, new AbortController().signal, {
      id,
    });
    expect(f.ui.save).not.toHaveBeenCalled();
    expect(
      agent.messages.find(
        (m) => m.role === "tool" && m.content.includes("permissionDenied"),
      ),
    ).toBeTruthy();
  });
  it("denies other-note reads before requesting their contents", async () => {
    const f = fixture();
    f.replies.splice(0, 2, f.call("read_note", { noteId: other }));
    f.ui.authorize = vi.fn(async () => false);
    await new AIHarness(f.request, id, f.ui, () => "ask").run(
      "read",
      { id, version: 1 },
      new AbortController().signal,
      { id },
    );
    expect(f.request).not.toHaveBeenCalledWith('/web/document',{noteId:other},expect.anything());
  });
  it("always confirms destructive tools even with full access", async () => {
    const f = fixture();
    f.replies.splice(0, 2, f.call("delete_note", { noteId: id }));
    f.ui.authorize = vi.fn(async () => false);
    await new AIHarness(f.request, id, f.ui, () => "full").run(
      "delete",
      { id, version: 1 },
      new AbortController().signal,
      { id },
    );
    expect(f.ui.authorize).toHaveBeenCalledWith(expect.any(String), true);
    expect(f.request.mock.calls.some((c) => c[0] === "/note/deleteNote")).toBe(
      false,
    );
  });
  it("repairs interrupted tool conversations without replaying their operations", () => {
    const f = fixture(),
      tool = f.call("create_note", {});
    const agent = new AIHarness(f.request, id, f.ui, () => "ask", {
      conversationId: id,
      messages: [{ role: "assistant", content: "", tool_calls: [tool] }],
    });
    expect(agent.messages.at(-1)?.role).toBe("tool");
    expect(f.ui.save).not.toHaveBeenCalled();
  });
});
