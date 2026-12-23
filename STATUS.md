# STATUS · AgentTarmac

> 单一事实源：本文件只放「现在是什么状态、真相在哪里」。具体条目状态在
> [`docs/optimization-tracker.md`](docs/optimization-tracker.md)，路线在
> [`docs/roadmap.md`](docs/roadmap.md)，决策在 [`docs/decision-log.tsv`](docs/decision-log.tsv)。

## 当前状态

- 产品：本地 Agent 放行台（daemon + Web 控制台 + Android 瘦客户端 + 桌面壳）。
- 构建身份：`go build ./cmd/agenthubd` 后在 `/healthz` 与设置页显示版本/commit/构建时间（`internal/buildinfo`）。
- 控制台：`index.html` + `console.css` + `console.js` 三文件，`-dev` 下磁盘热更新。
- 手机端：扫码/手动绑定、错误壳、重连 banner、日志导出、调试 intent；配对坏入口自动回滚。
- API 描述：`GET /openapi.json`（OpenAPI 3.1，路由表生成）。

## 文档地图

| 想知道 | 看这里 |
|---|---|
| 优化项进度与验收证据 | [`docs/optimization-tracker.md`](docs/optimization-tracker.md) |
| 下一步做什么 | [`docs/roadmap.md`](docs/roadmap.md) |
| 为什么这么定 | [`docs/decision-log.tsv`](docs/decision-log.tsv) |
| 测试范围与用例 | [`docs/TEST_PLAN.md`](docs/TEST_PLAN.md) |
| 当前 PRD | [`docs/PRD-external-session-governance-v0.5.md`](docs/PRD-external-session-governance-v0.5.md)、[`docs/PRD-console-ux-optimization.md`](docs/PRD-console-ux-optimization.md) |
| 旧 PRD/交接 | [`docs/archive/`](docs/archive/)、[`docs/HANDOFF-archive-20261107.md`](docs/HANDOFF-archive-20261107.md) |
| 接口 | `GET /openapi.json` 或 [`internal/server/web/openapi.json`](internal/server/web/openapi.json) |
| 手机配对设计 | [`docs/solution-design-phone-pairing.md`](docs/solution-design-phone-pairing.md) |

## 常用命令

```powershell
scripts/dev.ps1 build     # 构建 daemon
scripts/dev.ps1 test      # go test ./...
scripts/dev.ps1 dev       # -dev 模式启动（控制台热更新、bootstrap code 可复用）
scripts/dev.ps1 android   # Android APK
node qa/fake-phone.mjs pair http://127.0.0.1:8799 <token> --rebind   # 无真机跑配对/重绑链路
```

## 待办

见 optimization-tracker 的「状态清单」中非「完成/已撤销」的行。
