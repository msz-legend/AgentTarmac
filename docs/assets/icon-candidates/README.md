# 图标探索与候选记录（机器人 + 飞机跑道 → 最终选用 P）

> 状态：**已选定 P「汇流过闸 Merge Gate」并应用到全仓库**（见下方「已应用位置」）。其余 A–O 与 Q–T 保留为探索过程记录，不再作为正式资源。

## 已选定的正式标志：P · 汇流过闸 Merge Gate

- 正式矢量源：[../logo.svg](../logo.svg)（256×256，含 title/desc 无障碍文本）；栅格版：[../logo.png](../logo.png)（256×256）。
- 已应用位置：Web 顶栏 `.brand-glyph` 与 `/favicon.ico`（`internal/server/console.go` 发送 `web/logo.svg`）、README 三语文档头图与 `docs/assets/hero.svg` 左侧标、`desktop/icon.ico` 与 `launcher/AgentTarmac.ico`（16–256 多尺寸 ICO）、Android 自适应启动图标 `ic_fg.xml` + `ic_bg.xml`、通知栏单色小图标 `ic_stat.xml`（`ApprovalNotifier`）、扫码页头品牌标 `ic_brand.xml`（竖/横屏 layout）。
- 语义：青 / 紫 / 琥珀三股 Agent 流汇入主干 → 穿过带 ✓ 的琥珀闸门（统一审批）→ 化作向右渐隐的圆点（实时事件与审计留痕）。

## 第四轮：功能全景 Logo 候选（P–T）

抛开机器人 / 跑道引导，只按产品本身定位出发：**本地优先 · 多 Agent 统一托管 · 审批门控（带刹车的值班室）· 放行与审计留痕 · 实时通知**。

| 代号 | 名称 | 英文 | 文件 | 对应功能 |
| --- | --- | --- | --- | --- |
| **P ✅ 已选用** | 汇流过闸 | Merge Gate | [candidate-p-merge-gate.svg](candidate-p-merge-gate.svg) → [../../logo.svg](../../logo.svg) | 多股 Agent 流汇成一条主干，穿过带 ✓ 的闸门（统一审批），出来是一串点（实时事件与审计留痕）——一张图讲完整个数据流。 |
| Q | 信号灯 | Signal Gate | [candidate-q-signal-gate.svg](candidate-q-signal-gate.svg) | 琥珀灯亮起 = Agent 在危险动作前停下等你拍板；红与青待命。最直白的「带刹车的值班室」。 |
| R | 中枢放行 | Hub Core | [candidate-r-hub-core.svg](candidate-r-hub-core.svg) | 带 ✓ 的琥珀核心 = 唯一放行权；虚线轨道 + 四颗彩色节点 = 多 Agent 实时汇入同一中枢。 |
| S | A 字闸标 | A-Gate Mark | [candidate-s-a-gate-mark.svg](candidate-s-a-gate-mark.svg) | 品牌首字母 A：两条腿向上汇于顶点（多流归一），琥珀横杠是闸口，心里亮着一颗琥珀灯（人在环中）。 |
| T | 守望信标 | Watch Beacon | [candidate-t-watch-beacon.svg](candidate-t-watch-beacon.svg) | 常亮信标向四周发波 = 7×24 值班、实时通知，脚下三颗彩色节点 = 正在被看护的多个 Agent。 |

- 总览图：[preview-round4.png](preview-round4.png)
- 生成脚本：`.tmp/icons/build4.mjs`（本地临时目录，未入库）。

## 第三轮：横跑道 · Q 版机长 · 起降过程（K–N）

方向：跑道与主视线平行（横向贯通画面），飞机更 Q 版（缩小机身、放大机头/驾驶舱以突出 Agent 驾驶员），自右向左滑行；并用航迹 / 三连 / 通用图示表达「先降落、再升空」。

| 代号 | 名称 | 英文 | 文件 | 构思 |
| --- | --- | --- | --- | --- |
| K | 横跑道 · 触地复飞 | Touch & Go Banner | [candidate-k-horizontal-touch-go.svg](candidate-k-horizontal-touch-go.svg) | 跑道与视线平行横贯画面；Q 版大头飞机自右向左触地复飞，机长探头，虚线航迹与箭头交代「先降后升」。 |
| L | 起降三连 | Three-Step Land & Go | [candidate-l-three-step-land-go.svg](candidate-l-three-step-land-go.svg) | 一条横跑道上的三连拍：右机低头进近 → 中机触地 → 左机拉起，从右往左读完整「先降落后升空」。 |
| M | Q 版大机长 | Chibi Captain | [candidate-m-chibi-captain.svg](candidate-m-chibi-captain.svg) | 机头放大成一张圆脸、机身缩小，机器人机长在金色座舱里探出头；横跑道作底，最 Q 最突出 Agent。 |
| N | 起降图示 | Land & Go Pictogram | [candidate-n-land-go-pictogram.svg](candidate-n-land-go-pictogram.svg) | 机场指示牌式通用图示：横向跑道 + 右降左升两架 Q 版剪影，虚线航迹与接地点串起先降落后升空。 |

- 总览图：[preview-round3.png](preview-round3.png)
- 生成脚本：`.tmp/icons/build3.mjs`（本地临时目录，未入库）。

## 第二轮：跑道起降 · 机器人机长（G–J）

方向：强化机场跑道的纵深透视，还原「降落 → 触地 → 拉起复飞」场景，机器人 / Agent 标志作为飞机驾驶员从驾驶舱探出脑袋。

| 代号 | 名称 | 英文 | 文件 | 构思 |
| --- | --- | --- | --- | --- |
| G | 触地复飞 | Touch & Go | [candidate-g-touch-go.svg](candidate-g-touch-go.svg) | 透视跑道纵深拉满：客机刚触地（接地烟尘 + 轮胎擦痕）就拉起爬升，机长是露出座舱盖的机器人。 |
| H | 机长特写 | Captain's View | [candidate-h-captain-s-view.svg](candidate-h-captain-s-view.svg) | 正面迎来的客机特写：挡风玻璃里的大脸机器人飞行员，跑道在身后向远处延伸。 |
| I | 起降接力 | Land & Go | [candidate-i-land-go.svg](candidate-i-land-go.svg) | 一前一后讲完整故事：远处小飞机正沿虚线进近降落，近处主机拉起复飞、机长探头。 |
| J | 夜航徽章 | Night Flight | [candidate-j-night-flight.svg](candidate-j-night-flight.svg) | 圆形徽章里的黄昏跑道 + 爬升客机与机器人机长，仪式感最强（延续第一轮 C 的徽章形制）。 |

- 总览图：[preview-round2.png](preview-round2.png)
- 每个候选同时提供 256×256 矢量 SVG 与 512×512 PNG。
- 生成脚本：`.tmp/icons/build2.mjs`（本地临时目录，未入库）。

## 第一轮：多机器人与跑道（A–F）

| 代号 | 名称 | 英文 | 文件 | 构思 |
| --- | --- | --- | --- | --- |
| A | 跑道编队 | Formation | [candidate-a-formation.svg](candidate-a-formation.svg) | 透视跑道 + 三机梯队：领队居中，两架僚机压后，冲刺感最强。 |
| B | 滑行纵队 | Taxi Trail | [candidate-b-taxi-trail.svg](candidate-b-taxi-trail.svg) | 俯瞰斜向跑道，三台机器人纵列滑行，动感与纵深兼备。 |
| C | 机组徽章 | Squadron Badge | [candidate-c-squadron-badge.svg](candidate-c-squadron-badge.svg) | 圆形任务徽章：日出跑道，三位机组在跑道上列队，仪式感。 |
| D | T 字跑道 | T-Runway | [candidate-d-t-runway.svg](candidate-d-t-runway.svg) | 跑道拼成品牌首字母 T，三位机器人守在交叉口与两端。 |
| E | 塔台指挥 | Tower Control | [candidate-e-tower-control.svg](candidate-e-tower-control.svg) | 塔台亮灯发信号，三台机器人在跑道上待命，故事性最强。 |
| F | 彩色机组 | Color Crew | [candidate-f-color-crew.svg](candidate-f-color-crew.svg) | 三台机器人正脸特写，延续旧图标的琥珀/青/紫多 Agent 配色。 |

- 总览图：[preview.png](preview.png)（含 256/64/48/32/24/16 各尺寸效果）
- 生成脚本：`.tmp/icons/build.mjs`（本地临时目录，未入库）。

## 通用

- 配色沿用控制台/Android 设计令牌：暖炭底 `#1c1714`、琥珀主色 `#e0a458`、墨色 `#ece4da`，辅以青 `#57b2a6`、紫 `#9b86d9`。
- 选定方案为 P；各端资源已按 P 输出（见文件顶部「已应用位置」）。
