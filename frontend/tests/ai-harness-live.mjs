import { chromium, expect } from "@playwright/test";
import { existsSync } from "node:fs";
const {
  GEMSNOTE_AI_TEST_BASE: base,
  GEMSNOTE_AI_TEST_TOKEN: token,
  GEMSNOTE_AI_TEST_NOTE: noteId,
} = process.env;
if (
  process.env.GEMSNOTE_AI_E2E !== "1" ||
  !base ||
  new URL(base).hostname !== "127.0.0.1" ||
  !token ||
  !/^[a-f\d]{24}$/.test(noteId || "")
)
  throw new Error("Requires disposable local fixture");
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
    }),
    errors = [],
    proxies = [];
  page.on("pageerror", (error) => errors.push(error.message));
  page.on("request", (request) => {
    if (new URL(request.url()).pathname === "/api2/ai/proxy") {
      expect(new URL(request.url()).searchParams.has("token")).toBe(false);
      proxies.push(request.postDataJSON());
    }
  });
  await page.addInitScript((value) => {
    localStorage.setItem("gemsnote:language", "zh-CN");
    sessionStorage.setItem("gemsnote:api2-token", value);
  }, token);
  async function document() {
    const response = await fetch(base + "/api2/document", {
      method: "POST",
      headers: {
        Authorization: `Bearer ${token}`,
        "Content-Type": "application/json",
      },
      body: JSON.stringify({ noteId }),
    });
    expect(response.ok).toBe(true);
    return response.json();
  }
  const initial = await document();
  await page.goto(base + "/note/" + noteId);
  await page.getByRole("button", { name: "AI 助手", exact: true }).click();
  const panel = page.getByRole("dialog", { name: "AI 助手",exact:true });
  await expect(
    panel.getByRole("button", { name: "发送", exact: true }),
  ).toHaveCount(0);
  await expect(
    panel.getByText("包含当前笔记正文", { exact: true }),
  ).toHaveCount(0);
  await panel
    .getByRole("textbox", { name: "给 AI 的消息" })
    .fill("Improve this note with client tools");
  await panel.getByRole("textbox", { name: "给 AI 的消息" }).press("Enter");
  await expect(
    panel.getByRole("button", { name: "接受并保存", exact: true }),
  ).toBeVisible({ timeout: 45000 });
  expect((await document()).Content).toBe(initial.Content);
  expect(JSON.stringify(proxies[0].messages)).not.toContain(initial.Content);
  await panel.getByRole("button", { name: "接受并保存", exact: true }).click();
  await expect(
    panel.getByText("Harness completed", { exact: true }),
  ).toBeVisible({ timeout: 45000 });
  const saved = await document();
  expect(saved.Content).toBe("# AI HTTP body");
  expect(saved.Note.Title).toBe("AI HTTP title");
  expect(saved.Note.Usn).toBeGreaterThan(initial.Note.Usn);
  expect(saved.BlockExternalMedia).toBe(true);
  const ordinarySave = await fetch(base + "/api2/save", {
    method: "POST",
    headers: {
      Authorization: `Bearer ${token}`,
      "Content-Type": "application/json",
    },
    body: JSON.stringify({
      noteId,
      notebookId: saved.Note.NotebookId,
      title: saved.Note.Title,
      content: saved.Content,
      tags: saved.Note.Tags.join(","),
      isMarkdown: saved.Note.IsMarkdown,
      usn: saved.Note.Usn,
      blockExternalMedia: false,
    }),
  });
  expect((await ordinarySave.json()).Note.NoteId).toBe(noteId);
  expect((await document()).BlockExternalMedia).toBe(true);
  expect(proxies).toHaveLength(3);
  expect(JSON.stringify(proxies)).not.toContain(
    "PRIVATE_NATIVE_THINKING_FIXTURE",
  );
  expect(errors).toEqual([]);
  await page.reload();
  await page.getByRole("button", { name: "AI 助手", exact: true }).click();
  await expect(
    page.getByText("Harness completed", { exact: true }),
  ).toBeVisible();
  expect(proxies).toHaveLength(3);
  console.log(
    "Web client harness: real proxy/model tools, explicit diff approval, normal API2 save, private-state isolation and restored idle conversation passed",
  );
} finally {
  await browser.close();
}
