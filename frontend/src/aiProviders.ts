// Public API endpoints. Deployment origin permissions still apply.
export const aiProviders = [
  {
    id: "openai",
    name: "OpenAI",
    style: "openai-chat",
    url: "https://api.openai.com/v1",
    models: [] as string[],
  },
  {
    id: "claude",
    name: "Claude",
    style: "anthropic-messages",
    url: "https://api.anthropic.com/v1",
    models: [] as string[],
  },
  {
    id: "gemini",
    name: "Gemini",
    style: "openai-chat",
    url: "https://generativelanguage.googleapis.com/v1beta/openai",
    models: ["gemini-4-hydrogen"],
  },
  {
    id: "deepseek",
    name: "DeepSeek",
    style: "openai-chat",
    url: "https://api.deepseek.com",
    models: ["deepseek-chat", "deepseek-reasoner"],
  },
  {
    id: "qwen",
    name: "Qwen",
    style: "openai-chat",
    url: "https://dashscope.aliyuncs.com/compatible-mode/v1",
    models: ["qwen-plus", "qwen-max", "qwen-turbo"],
  },
  {
    id: "minimax",
    name: "MiniMax",
    style: "openai-chat",
    url: "https://api.minimax.io/v1",
    models: ["MiniMax-M3.1-Flash", "MiniMax-M3"],
  },
  {
    id: "glm",
    name: "GLM",
    style: "openai-chat",
    url: "https://open.bigmodel.cn/api/paas/v4",
    models: ["glm-5.3"],
  },
  {
    id: "opencode-go",
    name: "OpenCode Go",
    style: "openai-chat",
    url: "https://opencode.ai/inference/go/v1",
    models: [] as string[],
  },
  {
    id: "cline-pass",
    name: "Cline Pass",
    style: "openai-chat",
    url: "https://api.cline.bot/api/v1",
    models: [] as string[],
  },
  {
    id: "custom",
    name: "OpenAI Completion",
    style: "openai-chat",
    url: "",
    models: [] as string[],
  },
];
export function profileProvider(profile: {
  apiStyle: string;
  baseUrl: string;
}) {
  return (
    aiProviders.find(
      (p) =>
        p.id !== "custom" &&
        p.style === profile.apiStyle &&
        p.url === profile.baseUrl.replace(/\/+$/, ""),
    ) || aiProviders[aiProviders.length - 1]!
  );
}
