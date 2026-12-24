// Generates internal/server/web/openapi.json from the real route table in
// server.go so the spec can never drift from the code it documents.
import fs from "node:fs";

const src = fs.readFileSync("internal/server/server.go", "utf8");
const routes = [];
for (const m of src.matchAll(/mux\.HandleFunc\("([A-Z]+) ([^"]+)"/g)) {
  routes.push({ method: m[1].toLowerCase(), path: m[2] });
}

const summaries = {
  "get /healthz": "守护健康检查：版本、hubID、连接状态",
  "post /api/auth/session": "用一次性 bootstrap code 换取控制台会话",
  "post /api/auth/pair": "用配对 secret 换取控制台会话（扫码/手动输入）",
  "post /api/auth/refresh": "刷新当前控制台会话",
  "post /api/auth/logout": "注销当前控制台会话",
  "get /api/pairing/qr": "生成手机配对二维码与入口地址",
  "post /api/pairing/rebind": "重新绑定配对（旧 secret 立即失效）",
  "post /acp/frame": "ACP 帧入口：会话/任务/工具调用等统一协议",
  "post /api/hook/intake": "Agent hook 事件上报入口",
  "post /api/agent-requests": "创建 Agent 请求（对外）",
  "post /api/agent-requests/{id}/response": "回填 Agent 请求结果",
  "get /api/sessions": "会话列表",
  "get /api/sessions/{id}/export": "导出会话记录",
  "post /api/sessions/{id}/fork": "分叉会话",
  "post /api/sessions/{id}/continue": "继续会话",
  "post /api/tasks": "入队托管任务",
  "get /api/tasks": "任务列表（空集合返回 []）",
  "post /api/tasks/{id}/retry": "重试任务",
  "post /api/tasks/{id}/cancel": "取消任务",
  "post /api/tasks/queue/pause": "暂停任务队列",
  "post /api/tasks/queue/resume": "恢复任务队列",
  "post /api/sessions/{id}/terminal": "打开/创建会话终端",
  "get /api/sessions/{id}/terminal-ws": "终端 WebSocket（pty 双向流）",
  "get /api/tool-calls": "工具调用列表",
  "get /api/permission-requests": "待放行权限请求列表",
  "post /api/permission-requests/{id}/decision": "对权限请求做放行/拒绝决策",
  "post /api/clarifications/{id}/answer": "回答 Agent 澄清问题",
  "get /api/approvals": "放行请求列表",
  "get /api/approval-memory": "放行记忆列表",
  "put /api/approval-memory/{id}": "修改一条放行记忆",
  "delete /api/approval-memory/{id}": "删除一条放行记忆",
  "get /api/approval-memory/export": "导出放行记忆",
  "get /api/notifications": "通知列表",
  "get /api/events": "UI 事件环形缓冲（控制台实时数据源）",
  "get /api/agents": "已接入 Agent 类型与实例标识",
  "get /api/agent-configs": "本机 Agent 集成配置列表",
  "post /api/agent-configs": "新增 Agent 集成配置",
  "put /api/agent-configs/{kind}": "修改 Agent 集成配置",
  "delete /api/agent-configs/{kind}": "删除 Agent 集成配置",
  "get /api/rules": "放行规则列表",
  "get /api/rules/export": "导出放行规则",
  "put /api/rules/{id}": "修改规则",
  "post /api/rules": "恢复/新建规则",
  "delete /api/rules/{id}": "删除规则",
  "get /api/notify/status": "通知渠道状态",
  "post /api/notify/test": "发送测试通知",
  "post /api/push/subscribe": "注册浏览器 Web Push 订阅",
  "get /sw.js": "Service Worker（推送）",
  "get /vendor/{name}": "终端组件静态资源（白名单）",
  "get /console.css": "控制台样式（ETag 可复用）",
  "get /console.js": "控制台脚本（ETag 可复用）",
  "get /api/dev/assets": "开发模式：控制台源码哈希（页面热更新轮询）",
  "get /openapi.json": "本接口描述（OpenAPI 3.1）",
  "get /favicon.ico": "站点图标",
  "get /api/fs/roots": "文件系统根目录（文件选择器）",
  "get /api/fs/list": "列目录",
  "get /api/fs/recent": "最近访问目录",
  "post /api/fs/recent": "记录最近访问目录",
  "get /ws": "控制台实时事件 WebSocket",
  "get /{$}": "Web 控制台页面",
};

const tags = {
  "/healthz": "system", "/api/auth": "auth", "/api/pairing": "pairing",
  "/acp": "acp", "/api/hook": "acp", "/api/agent-requests": "acp",
  "/api/tasks": "tasks", "/api/sessions": "sessions", "/api/agents": "agents",
  "/api/agent-configs": "agents", "/api/tool-calls": "approvals",
  "/api/permission-requests": "approvals", "/api/clarifications": "approvals",
  "/api/approvals": "approvals", "/api/approval-memory": "approvals",
  "/api/rules": "rules", "/api/events": "events", "/api/notifications": "notify",
  "/api/notify": "notify", "/api/push": "push", "/api/fs": "fs", "/ws": "events",
  "/sw.js": "assets", "/vendor": "assets", "/console.css": "assets",
  "/console.js": "assets", "/openapi.json": "assets", "/favicon.ico": "assets", "/api/dev": "assets",
};

function tagFor(path) {
  for (const p of Object.keys(tags).sort((a, b) => b.length - a.length)) {
    if (path === p || path.startsWith(p)) return tags[p];
  }
  return "console";
}

const publicPaths = new Set([
  "/healthz", "/api/auth/session", "/api/auth/pair", "/sw.js", "/vendor/{name}",
  "/console.css", "/console.js", "/api/dev/assets", "/favicon.ico", "/",
]);

const paths = {};
for (const r of routes) {
  const p = r.path === "/{$}" ? "/" : r.path;
  paths[p] = paths[p] || {};
  const isPublic = publicPaths.has(p);
  const op = {
    operationId: (r.method + "-" + p).replace(/[^a-zA-Z0-9]+/g, "-").replace(/-+$/, ""),
    summary: summaries[`${r.method} ${r.path}`] || p,
    tags: [tagFor(p)],
    responses: {
      200: { description: "成功" },
      401: { description: "未认证或会话过期", content: { "application/json": { schema: { $ref: "#/components/schemas/Error" } } } },
    },
  };
  if (isPublic) op.security = [];
  if (["post", "put", "patch"].includes(r.method) && !["/api/auth/logout", "/api/tasks/queue/pause", "/api/tasks/queue/resume"].includes(p)) {
    op.requestBody = {
      required: false,
      content: { "application/json": { schema: { type: "object", additionalProperties: true, description: "JSON 字段见对应处理函数" } } },
    };
  }
  const params = [...p.matchAll(/\{([^}]+)\}/g)].map(m => m[1]);
  if (params.length && r.method !== "get") { /* path params live on the operation */ }
  if (params.length && r.method === "post") {
    op.parameters = params.map(name => ({ name, in: "path", required: true, schema: { type: "string" } }));
  }
  if (params.length && r.method === "get") {
    op.parameters = params.map(name => ({ name, in: "path", required: true, schema: { type: "string" } }));
  }
  if (p === "/api/auth/session") {
    op.requestBody = { required: true, content: { "application/json": { schema: {
      type: "object", required: ["code"], properties: { code: { type: "string", description: "一次性 bootstrap code（-dev 下可复用）" } },
    } } } };
  }
  if (p === "/api/auth/pair") {
    op.requestBody = { required: true, content: { "application/json": { schema: {
      type: "object", required: ["secret"], properties: { secret: { type: "string", description: "手机端配对 secret" } },
    } } } };
  }
  if (p === "/acp/frame") {
    op.requestBody = { required: true, content: { "application/json": { schema: {
      type: "object", required: ["method"], properties: {
        method: { type: "string", example: "session/new" },
        params: { type: "object", additionalProperties: true },
      },
    } } } };
  }
  paths[p][r.method] = op;
}

const doc = {
  openapi: "3.1.0",
  info: {
    title: "AgentTarmac daemon API",
    version: "0.2.1",
    description: "本地 Agent 放行台守护进程的 HTTP/WebSocket 接口。\n\n认证：`Authorization: Bearer <token>`（CLI/手机）或控制台会话 cookie `agenthub_session`（浏览器）。\n\n控制台页面：`/`；实时通道：`/ws`；手机配对：`GET /api/pairing/qr`。",
  },
  servers: [{ url: "http://127.0.0.1:8799", description: "默认监听地址" }],
  security: [{ bearerAuth: [] }, { cookieAuth: [] }],
  tags: [
    { name: "system" }, { name: "auth" }, { name: "pairing" }, { name: "acp" },
    { name: "tasks" }, { name: "sessions" }, { name: "agents" }, { name: "approvals" },
    { name: "rules" }, { name: "events" }, { name: "notify" }, { name: "push" },
    { name: "fs" }, { name: "assets" }, { name: "console" },
  ],
  paths,
  components: {
    securitySchemes: {
      bearerAuth: { type: "http", scheme: "bearer", description: "守护进程 API token" },
      cookieAuth: { type: "apiKey", in: "cookie", name: "agenthub_session", description: "控制台会话 cookie（HttpOnly, SameSite=Strict）" },
    },
    schemas: {
      Error: {
        type: "object",
        properties: {
          error: { type: "string", description: "错误信息" },
          code: { type: "string", description: "机器可读错误码，如 auth_missing / auth_invalid" },
          hint: { type: "string", description: "可执行的处理建议" },
        },
      },
    },
  },
};

fs.writeFileSync("internal/server/web/openapi.json", JSON.stringify(doc, null, 2) + "\n");
console.log(`openapi.json: ${routes.length} operations, ${Object.keys(paths).length} paths`);
