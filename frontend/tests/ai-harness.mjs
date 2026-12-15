import { chromium, expect } from "@playwright/test";
import { preview } from "vite";
import { fileURLToPath } from "node:url";
import { existsSync } from "node:fs";
const server = await preview({
  root: fileURLToPath(new URL("..", import.meta.url)),
  configFile: false,
  preview: { host: "127.0.0.1", port: 0 },
});
const base = `http://127.0.0.1:${server.httpServer.address().port}`;
const desktop = process.env.GEMSNOTE_AI_TEST_DESKTOP === 'true';
const executablePath = ["/usr/bin/chromium", "/usr/bin/google-chrome"].find(
  existsSync,
);
const browser = await chromium.launch({
  headless: true,
  ...(executablePath ? { executablePath } : {}),
});
try {
  const page = await browser.newPage({
      viewport: { width: 1400, height: 1000 },
      reducedMotion: "reduce",
    }),
    errors = [];
  await page.addInitScript(() => {
    localStorage.setItem("gemsnote:language", "zh-CN");
    sessionStorage.setItem("gemsnote:api2-token", "fixture-token");
  });
  page.on("pageerror", (error) => errors.push(error.message));
  const owner = "507f1f77bcf86cd799439011",
    id = "507f1f77bcf86cd799439012",
    book = "507f1f77bcf86cd799439013",
    profile = "507f1f77bcf86cd799439014";
  let mcpMode=false,mcpCalls=0,mcpCallId='',mcpReadSequence=false,mcpRisk='write',mcpFail=true,mcpRevision='a'.repeat(64);
  const mcpService='507f1f77bcf86cd799439015';
  let doc = {
      Note: {
        NoteId: id,
        UserId: owner,
        NotebookId: book,
        Title: "Original",
        Tags: [],
        Usn: 1,
        IsMarkdown: true,
      },
      Content: "Original body",
      Writable: true,
    },
    calls = 0,
    saves = 0,
    dropNextSave = false;
  await page.route("**/api2/**", async (route) => {
    const req = route.request(),
      path = new URL(req.url()).pathname;
    let data = { Ok: true };
    if (path === "/api2/bootstrap")
      data = {
        Desktop: desktop,
        Host: desktop ? 'https://fixture.example' : '',
        User: { UserId: owner, Username: "fixture" },
        AI: { Configured: !desktop, Available: false, ProbeSupported: desktop },
        MCP:{Configured:mcpMode},
        Notebooks: [{ NotebookId: book, Title: "Book", NumberNotes: 1 }],
        Tags: [],
        SharedNotebooks: {},
      };
    else if (path === "/api2/notes") data = [doc.Note];
    else if (path === "/api2/document") data = doc;
    else if (path === "/api2/attachments") data = [];
    else if(path==='/api2/mcp/services')data={Ok:true,Services:[{service:{id:mcpService,name:'Browser MCP fixture',mode:'public'},enabled:true}]};
    else if(path==='/api2/mcp/tools')data={Ok:true,Total:1,Tools:[{name:'external_write',description:'Synthetic only',inputSchema:{type:'object'},schemaDigest:'b'.repeat(64),risk:mcpRisk,serviceId:mcpService,serviceName:'Browser MCP fixture',identity:'public',revision:mcpRevision}]};
    else if(path==='/api2/mcp/calls'){mcpCalls++;mcpCallId=req.postDataJSON().id;if(mcpFail){await route.abort('failed');return}data={Ok:true,Call:{id:mcpCallId,status:'completed',result:{text:'Read result',isError:false,truncated:false}}}}
    else if(path===`/api2/mcp/calls/${mcpCallId}`)data={Ok:true,Call:{id:mcpCallId,status:'completed',result:{text:'Recovered browser fixture result',isError:false,truncated:false}}};
    else if (path === "/api2/ai/profiles")
      data = {
        Ok: true,
        Profiles: [
          {
            id: profile,
            label: "Model",
            model: "fixture",
            version: 1,
            default: true,
          },
        ],
      };
    else if (path === "/api2/ai/proxy") {
      const body = req.postDataJSON();
      calls++;
      const step = body.messages.filter((m) => m.role === "tool").length;
      const tool =
        mcpMode ? (step===0?{name:'mcp_find_tools',args:{query:'fixture'}}:step===1||mcpReadSequence&&step===2?{name:'mcp_call_tool',args:{serviceId:mcpService,tool:'external_write',revision:mcpRevision,arguments:{text:step===1?'browser payload':'different search query'}}}:null) : step === 0
          ? { name: "read_note", args: { noteId: id } }
          : step === 1
            ? {
                name: "edit_note",
                args: {
                  noteId: id,
                  oldText: "Original body",
                  newText: "Updated body",
                },
              }
            : null;
      data = {
        Ok: true,
        Result: {
          message: {
            role: "assistant",
            content: tool ? "" : "Done",
            ...(tool
              ? {
                  tool_calls: [
                    {
                      id: "call" + step,
                      type: "function",
                      function: {
                        name: tool.name,
                        arguments: JSON.stringify(tool.args),
                      },
                    },
                  ],
                }
              : {}),
          },
          inputTokens: 20,
          outputTokens: 10,
        },
      };
    } else if (path === "/api2/save") {
      const body = req.postDataJSON();
      expect(body.usn).toBe(doc.Note.Usn);
      if (body.blockExternalMedia === true) {
        expect(body.expectedLocalUsn).toBe(desktop ? body.usn : undefined);
      }
      saves++;
      doc = {
        ...doc,
        BlockExternalMedia: true,
        Content: body.content,
        Note: { ...doc.Note, Title: body.title, Usn: doc.Note.Usn + 1 },
      };
      data = doc;
      if (dropNextSave) {
        dropNextSave = false;
        await route.abort("failed");
        return;
      }
    }
    if (path === "/api2/ai/proxy")
      await route.fulfill({
        contentType: "text/event-stream",
        body: "event: result\ndata: " + JSON.stringify(data.Result) + "\n\n",
      });
    else await route.fulfill({ json: data });
  });
  await page.goto(base + "/note/" + id);
  await page.getByRole("button", { name: "AI 助手", exact: true }).click();
  const panel = page.getByRole("dialog", { name: "AI 助手",exact:true });
  await expect(panel.getByText('包含当前笔记正文', {exact:true})).toHaveCount(0);
  await expect(panel.getByText('其他笔记本授权范围', {exact:true})).toHaveCount(0);
  await expect(panel.getByRole('button', {name:'发送',exact:true})).toHaveCount(0);
  expect(await panel.evaluate(node=>getComputedStyle(node).position)).toBe('fixed');
  const aiButton=page.getByRole('button',{name:'AI 助手',exact:true}),avatar=page.getByRole('button',{name:'用户菜单',exact:true});
  const entry=await aiButton.boundingBox(),avatarBox=await avatar.boundingBox();
  expect(entry.x+entry.width).toBeLessThan(avatarBox.x);
  expect(entry.width).toBe(entry.height);
  const beforeDrag=await panel.boundingBox(),header=panel.locator('.divider strong');
  const grip=await header.boundingBox();
  await page.mouse.move(grip.x+grip.width/2,grip.y+grip.height/2);await page.mouse.down();await page.mouse.move(grip.x-180,grip.y+60,{steps:8});await page.mouse.up();
  await expect.poll(async()=> (await panel.boundingBox()).x).toBeLessThan(beforeDrag.x);
  await expect.poll(async()=> (await panel.boundingBox()).y).toBeGreaterThan(beforeDrag.y);
  const input = panel.getByRole("textbox", { name: "给 AI 的消息" });
  await expect(panel.getByRole('button',{name:'清空',exact:true})).toHaveCount(0);
  async function resetConversation(){
    // Reset only this fixture's cached conversation between independent cases.
    await expect(panel.getByRole('combobox',{name:'授权',exact:true})).toBeEnabled();
    await page.evaluate(()=>{for(const key of Object.keys(sessionStorage))if(key.startsWith('gemsnote:ai-harness:'))sessionStorage.removeItem(key)});
    await page.reload();await page.getByRole('button',{name:'AI 助手',exact:true}).click();
  }
  await input.fill("line one");
  await input.press("Alt+Enter");
  await input.press("a");
  await expect(input).toHaveValue("line one\na");
  expect(calls).toBe(0);
  await input.dispatchEvent("keydown", { key: "Enter", isComposing: true });
  expect(calls).toBe(0);
  await input.press("Enter");
  await expect(
    panel.getByRole("button", { name: "接受并保存", exact: true }),
  ).toBeVisible();
  expect(saves).toBe(0);
  expect(calls).toBe(2);
  await panel.getByRole("button", { name: "接受并保存", exact: true }).click();
  await expect(panel.getByText("Done", { exact: true })).toBeVisible();
  expect(saves).toBe(1);
  await expect(panel.locator('.changes')).toHaveCount(0);
  await panel.getByRole("button", { name: "撤销修改", exact: true }).click();
  await expect.poll(() => doc.Content).toBe("Original body");
  expect(saves).toBe(2);
  await panel.getByRole("button", { name: "收起", exact: true }).click();
  await page.getByRole("button", { name: "AI 助手", exact: true }).click();
  await expect(panel.getByText("Done", { exact: true })).toBeVisible();
  expect(calls).toBe(3);
  await resetConversation();
  await panel
    .getByRole("combobox", { name: "授权", exact: true })
    .selectOption("full");
  await input.fill("Edit with full access");
  await input.press("Enter");
  await expect(panel.getByText("Done", { exact: true })).toBeVisible();
  expect(saves).toBe(3);
  await expect(panel.locator(".changes")).toHaveCount(0);
  await expect(
    panel.getByRole("button", { name: "接受并保存", exact: true }),
  ).toHaveCount(0);
  await panel.getByRole("button", { name: "撤销修改", exact: true }).click();
  await expect.poll(() => doc.Content).toBe("Original body");
  await resetConversation();
  await panel
    .getByRole("combobox", { name: "授权", exact: true })
    .selectOption("read");
  await input.fill("Read-only authorization still asks before editing");
  await input.press("Enter");
  await expect(
    panel.getByRole("button", { name: "接受并保存", exact: true }),
  ).toBeVisible();
  expect(saves).toBe(4);
  await panel.getByRole("button", { name: "拒绝", exact: true }).click();
  await expect(panel.getByText("Done", { exact: true })).toBeVisible();
  expect(saves).toBe(4);
  expect(errors).toEqual([]);
  const beforeLostResponse = calls;
  await resetConversation();
  await panel
    .getByRole("combobox", { name: "授权", exact: true })
    .selectOption("full");
  dropNextSave = true;
  await input.fill("Save with a lost response");
  await input.press("Enter");
  await expect(
    panel.getByRole("button", { name: "核对保存结果", exact: true }),
  ).toBeVisible();
  expect(calls).toBe(beforeLostResponse + 2);
  expect(doc.Content).toBe("Updated body");
  const writesBeforeRecovery = saves;
  await page.reload();
  await page.getByRole("button", { name: "AI 助手", exact: true }).click();
  await panel
    .getByRole("button", { name: "核对保存结果", exact: true })
    .click();
  await expect(
    panel.getByRole("button", { name: "核对保存结果", exact: true }),
  ).toHaveCount(0);
  expect(saves).toBe(writesBeforeRecovery);
  expect(calls).toBe(beforeLostResponse + 2);
  await expect(input).toBeEnabled();
  const lastUser = panel.locator("article.user").last();
  await lastUser.getByRole("button", { name: "编辑消息" }).click();
  await lastUser
    .getByRole("textbox", { name: "编辑已发送消息" })
    .fill("Edited message");
  await lastUser.getByRole("button", { name: "取消" }).click();
  await expect(lastUser).toContainText("Save with a lost response");
  await lastUser.getByRole("button", { name: "编辑消息" }).click();
  await lastUser
    .getByRole("textbox", { name: "编辑已发送消息" })
    .fill("Edited message");
  const beforeEdit = calls;
  await lastUser.getByRole("button", { name: "发送修改" }).click();
  await expect(panel.locator("article.user").last()).toContainText(
    "Edited message",
  );
  await expect.poll(() => calls).toBeGreaterThan(beforeEdit);
  const beforeResend = calls;
  await panel
    .locator("article.user")
    .last()
    .getByRole("button", { name: "重发消息" })
    .click();
  await expect.poll(() => calls).toBeGreaterThan(beforeResend);
  expect(errors).toEqual([]);
  {
    // Start a clean conversation after the existing note-write regression.
    await expect(panel.getByText('Done',{exact:true})).toBeVisible();
    calls=0;mcpMode=true;await resetConversation();
    const mcpLink=panel.getByRole('button',{name:'MCP 详情',exact:true});await expect(mcpLink).toBeVisible();
    expect(await panel.locator('.options').evaluate(el=>el.lastElementChild?.textContent)).toBe('MCP');
    const beforeOptions=await panel.locator('.options').boundingBox();await mcpLink.click();
    const mcpDialog=page.getByRole('dialog',{name:'MCP 详情',exact:true});await expect(mcpDialog).toBeVisible();
    await expect(mcpDialog).toContainText('Browser MCP fixture');await expect(mcpDialog).toContainText('Synthetic only');
    const afterOptions=await panel.locator('.options').boundingBox();expect(afterOptions.height).toBe(beforeOptions.height);
    const mcpTool=mcpDialog.getByRole('checkbox',{name:/^external_write/});await mcpTool.uncheck();
    await mcpDialog.getByRole('button',{name:'关闭',exact:true}).click();await expect(mcpDialog).toHaveCount(0);
    await page.reload();await page.getByRole('button',{name:'AI 助手',exact:true}).click();
    await mcpLink.click();await expect(mcpTool).not.toBeChecked();await mcpTool.check();await mcpDialog.getByRole('button',{name:'关闭',exact:true}).click();
    await panel.getByRole('combobox',{name:'授权',exact:true}).selectOption('full');
    await input.fill('Use the synthetic external tool');await input.press('Enter');
    await expect(panel.locator('.permission')).toContainText('Browser MCP fixture');
    await expect(panel.locator('.permission')).toContainText('browser payload');
    expect(mcpCalls).toBe(0);
    await panel.getByRole('button',{name:'允许',exact:true}).click();
    await expect(panel.locator('.permission')).toContainText('MCP 调用失败，是否重试？');
    await expect(panel.locator('.permission')).toContainText('重试可能造成重复写入');
    await panel.getByRole('button',{name:'取消',exact:true}).click();
    await expect(panel.getByRole('button',{name:'查询调用结果',exact:true})).toBeVisible();expect(mcpCalls).toBe(1);
    await expect(panel.getByRole('alert')).toContainText('MCP 调用结果未确认');
    await expect(input).toBeDisabled();
    await page.reload();await page.getByRole('button',{name:'AI 助手',exact:true}).click();
    await expect(panel.getByRole('button',{name:'查询调用结果',exact:true})).toBeVisible();
    await panel.getByRole('button',{name:'查询调用结果',exact:true}).click();
    await expect(panel.getByRole('button',{name:'查询调用结果',exact:true})).toHaveCount(0);
    await expect(input).toBeEnabled();
    await expect(panel.getByText('已取回 MCP 结果：Recovered browser fixture result',{exact:true})).toBeVisible();
    expect(mcpCalls).toBe(1);expect(errors).toEqual([]);
    await resetConversation();mcpRisk='read';mcpFail=true;
    const retryBefore=mcpCalls;
    await input.fill('Retry a failed read');await input.press('Enter');
    await expect(panel.locator('.permission')).toContainText('MCP 调用失败，是否重试？');
    expect(mcpCalls).toBe(retryBefore+1);mcpFail=false;
    await panel.getByRole('button',{name:'重试',exact:true}).click();
    await expect(panel.getByText('Done',{exact:true})).toBeVisible();expect(mcpCalls).toBe(retryBefore+2);await expect(panel.locator('.permission')).toHaveCount(0);
  }
  {
    mcpReadSequence=true;mcpRisk='read';mcpFail=false;await resetConversation();
    const before=mcpCalls,permission=panel.locator('.permission');
    await input.fill('Read twice with different search terms');await input.press('Enter');
    await expect(panel.getByText('Done',{exact:true})).toBeVisible();expect(mcpCalls).toBe(before+2);await expect(permission).toHaveCount(0);
    // Catalog discovery and reviewed reads remain automatic after restore/resend.
    await page.reload();await page.getByRole('button',{name:'AI 助手',exact:true}).click();
    await panel.locator('article.user').last().getByRole('button',{name:'重发消息'}).click();
    await expect.poll(()=>mcpCalls).toBe(before+4);await expect(panel.getByText('Done',{exact:true})).toBeVisible();await expect(permission).toHaveCount(0);
    // A tool changed to unknown risk needs confirmation even in ask mode.
    mcpRevision='c'.repeat(64);mcpRisk='unknown';await panel.locator('article.user').last().getByRole('button',{name:'重发消息'}).click();
    await expect(permission).toContainText('browser payload');expect(mcpCalls).toBe(before+4);
    await permission.getByRole('button',{name:'拒绝',exact:true}).click();await expect(panel.getByText('Done',{exact:true})).toBeVisible();
    mcpRisk='read';await resetConversation();await panel.getByRole('combobox',{name:'授权',exact:true}).selectOption('read');
    await input.fill('Read-only authorization needs no per-call prompt');await input.press('Enter');
    await expect.poll(()=>mcpCalls).toBe(before+6);await expect(panel.getByText('Done',{exact:true})).toBeVisible();await expect(permission).toHaveCount(0);expect(errors).toEqual([]);
  }
  console.log(
    "Web harness UI: Enter/Alt+Enter, diff approval, undo, restore/resend, MCP dialog, automatic reviewed reads and explicit error retry passed",
  );
} finally {
  await browser.close();
  await server.close();
}
