
"use strict";
const BOOT = window.__TARMAC_BOOT__ || {token:"", version:"", commit:"", buildTime:"", addr:"", instance:"hub"};
// #17: real daemon instance identity (hubID), shown next to each agent.
const INSTANCE = BOOT.instance || "hub";
// P0-3: the console token lives in localStorage so every tab of this origin
// shares one daemon session — a new tab enters without a bootstrap code.
// sessionStorage keeps legacy-migrated tokens readable once.
const TOKEN_LSK = "agenthub.token";
let TOKEN = localStorage.getItem(TOKEN_LSK) || sessionStorage.getItem(TOKEN_LSK) || "";
// Relay hub prefix: /{hubID}/... when served through a relay, empty on direct
// desktop connections. All HTTP/WS requests must share this prefix.
const HUB_PREFIX = location.pathname.match(/^\/([0-9a-fA-F-]{36})\//);
const BASE = HUB_PREFIX ? "/" + HUB_PREFIX[1] : "";
function bridgeCall(name){
  try {
    const bridge = window.AgentHubBridge;
    if (!bridge || typeof bridge[name] !== "function") return "";
    return bridge[name]();
  } catch(e){ return ""; }
}
function pairSecret(){ return String(bridgeCall("getPairSecret") || ""); }
// Auto pair is single-flight: boot and any in-flight 401 recovery share one
// attempt, and api() retries the original request at most once.
let pairPromise = null;
function persistToken(tok){
  try {
    if (tok){ localStorage.setItem(TOKEN_LSK, tok); sessionStorage.removeItem(TOKEN_LSK); }
    else { localStorage.removeItem(TOKEN_LSK); sessionStorage.removeItem(TOKEN_LSK); }
  } catch(e){}
}
const $ = s => document.querySelector(s);
const $$ = s => Array.from(document.querySelectorAll(s));
const esc = s => String(s == null ? "" : s).replace(/[&<>"']/g, c => ({"&":"&amp;","<":"&lt;",">":"&gt;",'"':"&quot;","'":"&#39;"}[c]));
// Long agent/task IDs are UUID-like; keep them scannable with a full-ID tooltip.
const shortId = id => { const s = String(id||""); return s.length > 18 ? s.slice(0,8) + "…" + s.slice(-6) : s; };

/* ---------- i18n ---------- */
const ROWS = [
["· 放行台","· Clearance","· クリアランス"],
["daemon","daemon","daemon"],
["Agent","Agents","エージェント"],
["待放行","Pending","承認待ち"],
["排队中","Queued","実行待ち"],
["运行中","Running","実行中"],
["失败","Failed","失敗"],
["已完成","Finished","完了"],
["失联","Unreachable","応答なし"],
["等待输入","Awaiting input","入力待ち"],
["会话","Sessions","セッション"],
["连接中…","connecting…","接続中…"],
["全局态势","Status Board","态势ボード"],
["本机所有 Agent 的运行状态、待放行请求与最近事件，一屏看完。","Every agent on this machine — state, pending requests and recent events on one screen.","本机のすべての Agent の状態・承認待ち・最近のイベントを一枚の画面で。"],
["在线 Agent","Agents online","オンライン Agent"],
["活跃会话","Active sessions","アクティブセッション"],
["需要你决策","Needs your decision","判断が必要"],
["事件总数","Total events","イベント総数"],
["含历史","including history","履歴を含む"],
["Agent  roster","Agent roster","Agent 一覧"],
["全部","All","すべて"],
["仅活跃","Active only","アクティブのみ"],
["总会话","All sessions","全会話"],
["没有活跃会话","No active sessions","アクティブなセッションなし"],
["待放行请求","Pending requests","承認待ちリクエスト"],
["最近事件","Recent events","最近のイベント"],
["暂无数据","No data yet","データなし"],
["放行台","Clearance Desk","クリアランスデスク"],
["本机所有 Agent 的权限请求汇到一处。键盘 1–4 决策，全程不需要鼠标。","All permission requests from every agent on this machine, in one place. Decide with keys 1–4 — no mouse needed.","本机のすべての Agent の権限リクエストを一ヵ所に。キー 1–4 で判断でき、マウスは不要。"],
["每个 Agent 可以并行多个会话。会话卡带工具调用与审批留痕；「继续此会话」经 Hub 命令总线直达 Agent。","Each agent can run several sessions in parallel. Cards carry tool-call and approval history; \"Continue\" reaches the agent via the Hub command bus.","各 Agent は複数のセッションを並行できます。カードにはツール呼び出しと承認の履歴があり、「再開」は Hub 経由で Agent に届きます。"],
["事件流","Event Stream","イベントストリーム"],
["所有 Agent 的事件按时间顺序流动；daemon 生命周期内可回溯，持久审计在 SQLite。","Every agent's events in time order, replayable for the daemon's lifetime; durable audit lives in SQLite.","すべての Agent のイベントを時系列で。daemon の稼働中は遡及可能、永続監査は SQLite へ。"],
["放行规则","Policy Rules","承認ルール"],
["「本会话放行」与「永久放行」会写成审批记忆，后续同类请求自动放行；高危操作永远不自动放行。","\"Allow for this session\" and \"Allow always\" become approval memories; later matching requests are auto-allowed. High-risk operations are never auto-approved.","「このセッションで承認」と「常に承認」は承認メモリになり、以降の同一リクエストは自動承認。高リスク操作は自動承認されません。"],
["设置","Settings","設定"],
["本机 daemon 的连接信息与界面偏好。","Connection details and interface preferences for this machine's daemon.","本机 daemon の接続情報と表示設定。"],
["daemon 地址","Daemon address","daemon アドレス"],
["API 与 WebSocket 共用同一 token","API and WebSocket share one token","API と WebSocket は同一トークン"],
["访问 token","Access token","アクセストークン"],
["由 daemon 注入本页；不要分享给他人","Injected into this page by the daemon — do not share","daemon がこのページに注入。他人と共有しないでください"],
["版本","Version","バージョン"],
["会话保留期","Session retention","セッション保持期間"],
["超过保留期的会话自动清理（决策 G）","Sessions older than the retention window are purged automatically","保持期間を過ぎたセッションは自動的に削除されます"],
["界面语言","Interface language","表示言語"],
["默认跟随浏览器语言","Follows the browser language by default","既定はブラウザの言語"],
["拒绝此请求","Reject this request","このリクエストを拒否"],
["拒绝后该工具调用不会执行。复验说明会写入审计记录。","The tool call will not run. Your note is written to the audit record.","拒否するとそのツール呼び出しは実行されません。メモは監査記録に残ります。"],
["复验说明（可选）— 例如：不要删这个目录","Review note (optional) — e.g. do not delete this directory","再確認メモ（任意）— 例: このディレクトリを削除しないでください"],
["取消","Cancel","キャンセル"],
["确认拒绝","Confirm rejection","拒否を確定"],
["放行一次","Allow once","一度だけ許可"],
["本会话放行","Allow for this session","このセッションで許可"],
["永久放行","Allow always","常に許可"],
["再次点击确认","Click again to confirm","もう一度クリックで確定"],
["拒绝","Reject","拒否"],
["只允许这一次","Only this once","今回のみ許可"],
["本会话内同类操作不再询问","Same tools in this session won't ask again","このセッションでは再度確認しません"],
["以后同类操作都不再询问 · 需二次确认","Same tools never ask again · double confirm","以後も確認しません · 二重確認"],
["本次不执行 · 可填写原因供记录","Not this time · add an optional reason","今回は実行しない · 理由を記録できます"],
["仅展示 · 需原窗口处理","Display only · handle in the original window","表示のみ · 元のウィンドウで処理"],
["信息不完整 · 仅可查看","Incomplete context · view only","情報不完全 · 表示のみ"],
["该请求来自重启前，需回到原窗口处理","Raised before the last restart · handle it in the original window","再起動前のリクエスト · 元のウィンドウで処理してください"],
["已连接","connected","接続済み"],
["已断开","disconnected","切断"],
["删除","delete","削除"],
["撤销","Undo","元に戻す"],
["已撤销删除","Deletion undone","削除を取り消しました"],
["撤销失败：缺少规则数据","Undo failed: rule data missing","取り消し失敗：ルールデータがありません"],
["确认删除规则","Delete rule?","ルールを削除しますか？"],
["确认删除审批记忆","Delete approval memory?","承認メモリを削除しますか？"],
["桌面通知","Desktop notifications","デスクトップ通知"],
["在浏览器弹出权限请求、失败与任务完成提醒","Pop a browser notification for permission requests, failures and task completion","権限リクエスト・失敗・タスク完了をブラウザ通知で知らせる"],
["启用通知","Enable notifications","通知を有効にする"],
["任务完成通知","Task-completion notifications","タスク完了通知"],
["任务结束时推送提醒","Notify me when a task finishes","タスク終了時に通知する"],
["飞书 webhook","Feishu webhook","Feishu Webhook"],
["服务端推送通道状态（daemon 侧发送）","Server-side push channel status (sent by the daemon)","サーバー側プッシュ通知の状態（daemon が送信）"],
["发送测试","Send test","テスト送信"],
["继续此会话","Continue this session","このセッションを再開"],
["目标会话","Target session","対象セッション"],
["输入新任务…","Enter a new task…","新しいタスクを入力…"],
["发送","Send","送信"],
["未支持","Unsupported","非対応"],
["未授权","Not allowed","未許可"],
["已开启","On","有効"],
["未开启","Off","未設定"],
["重试","Retry","再試行"],
["重试推送注册","Retry push registration","プッシュ登録を再試行"],
["SW 注册失败","Service-worker registration failed","SW 登録に失敗しました"],
["推送订阅失败","Push subscription failed","プッシュ購読に失敗しました"],
["服务端未登记订阅","Server did not record the subscription","サーバーに購読が未登録"],
["部分成功","Partial","部分成功"],
["SW 已订阅","SW subscribed","SW 購読済み"],
["后台推送已开启（SW 已订阅）","Background push enabled (SW subscribed)","バックグラウンドプッシュ有効（SW 購読済み）"],
["后台推送不可用（缺少 VAPID 公钥或 SW 支持）","Background push unavailable (missing VAPID key or SW support)","バックグラウンドプッシュ不可（VAPID 鍵または SW 非対応）"],
["权限已授予，但服务端未登记订阅","Permission granted, but the server did not record the subscription","権限は付与済みだがサーバー未登録"],
["该放行请求已处理，可在事件流中查看结果","That approval was already handled — see the event stream","この承認は処理済みです — イベントストリームで確認できます"],
["该任务已不在列表中","That task is no longer in the list","そのタスクは一覧にありません"],
["该会话已不在列表中","That session is no longer in the list","そのセッションは一覧にありません"],
["已拒绝","Blocked","拒否"],
["开","On","オン"],
["关","Off","オフ"],
["已配置","Configured","設定済み"],
["尾号","tail","末尾"],
["未配置","Not configured","未設定"],
["未知","Unknown","不明"],
["请输入新任务内容","Enter a task to continue","再開するタスクを入力してください"],
["请选择或输入工作目录","Choose or enter a working directory","作業ディレクトリを選択・入力してください"],
["请输入任务内容","Enter the task text","タスク内容を入力してください"],
["操作冲突：对象状态已变化，请刷新后重试","Conflict: the object changed — refresh and retry","競合：対象が変更されました。更新して再試行してください"],
["该会话当前无法打开终端","This session cannot open a terminal right now","このセッションは現在ターミナルを開けません"],
["分叉副本无法继续","Fork copies cannot continue","フォークコピーは継続できません"],
["未配置通知通道：请用 -feishu-webhook 或 -wecom-webhook 参数启动 daemon 后重试","No notification channel: start the daemon with -feishu-webhook or -wecom-webhook and retry","通知チャネル未設定：-feishu-webhook または -wecom-webhook 付きで daemon を起動して再試行"],
["已提交，等待 Agent 响应","Submitted — waiting for the agent","送信しました。Agent の応答を待っています"],
["飞书测试消息已发送","Feishu test message sent","Feishu テストメッセージを送信しました"],
["桌面通知已开启","Desktop notifications on","デスクトップ通知を有効にしました"],
["桌面通知未获授权","Desktop notifications not allowed","デスクトップ通知が許可されていません"],
["会话失败","Session failed","セッション失敗"],
["任务完成","Task finished","タスク完了"],
["错误","Error","エラー"],
["永久放行需二次确认：请再点一次「永久放行」","Permanent allow needs a second confirmation — tap \"Allow always\" once more","永久許可には二次確認が必要です — もう一度「常に許可」をタップ"],
["放行队列已清空 · 新请求会即时出现在这里","Clearance queue is empty — new requests appear here instantly","承認キューは空です — 新しいリクエストはここに即座に表示されます"],
["该请求已在其他窗口处理过，已同步最新结果","Handled in another window — latest result synced","別のウィンドウで処理されました — 最新結果を同期しました"],
["用户问题","Your question","あなたの質問"],
["近期会话","Recent session","直近のセッション"],
["权限选项","Permission options","権限オプション"],
["Agent 给出的选项","Options offered by the agent","Agent の選択肢"],
["本次放行","Allow once","今回のみ許可"],
["会话内放行","Allow in session","セッション内で許可"],
["永久拒绝","Always reject","常に拒否"],
["拒绝一次","Reject once","一度だけ拒否"],
["任务描述","Task prompt","タスク内容"],
["days","days","日"],
["推送通知（Service Worker）","Push notifications (Service Worker)","プッシュ通知（Service Worker）"],
["关闭所有 Hub 标签页后仍可收到高危审批与失败提醒","High-risk approvals and failures reach you even with every Hub tab closed","Hub のタブを全て閉じても高リスク承認と失敗が届きます"],
["分叉继续","Fork & continue","フォークして継続"],
["打开内嵌终端","Open embedded terminal","埋め込みターミナルを開く"],
["内嵌终端不可用","Embedded terminal unavailable","埋め込みターミナルは利用不可"],
["已断开 · 重试","Disconnected · retry","切断 · 再試行"],
["返回会话","Back to sessions","セッションへ戻る"],
["需要澄清","Needs clarification","澄清が必要"],
["会话已不再等待输入，待确认的澄清已收起","Session is no longer awaiting input; pending clarifications were dismissed","セッションは入力待ちではなくなったため、確認待ちのカードを閉じました"],
["待确认","Pending confirmation","確認待ち"],
["回答","Answer","回答"],
["回答已提交","Answer submitted","回答を送信しました"],
["输入回答…","Enter your answer…","回答を入力…"],
["提交","Submit","送信"],
["请输入回答","Enter an answer first","回答を入力してください"],
["本地 Agent 接入","Local agent integrations","ローカル Agent 連携"],
["OpenRouter Top 7 名单","OpenRouter Top 7 roster","OpenRouter Top 7 一覧"],
["添加配置","Add config","設定を追加"],
["配置已添加","Config added","設定を追加しました"],
["未连接","Not connected","未接続"],
["启用=允许该 kind 的事件进入提示链路；实际接入仍需运行连接命令","Enabling only lets this kind's events enter the notification pipeline; the agent still must be connected via the connect command","有効化は通知パイプラインへの許可のみ。接続には接続コマンドの実行が必要です"],
["待确认，暂不提供官方接入命令","Pending review — no official connect command is offered yet","確認待ち：公式接続コマンドは未提供です"],
["已预填官方接入信息，确认后提交","Official connect fields prefilled — review, then submit","公式接続情報をプリフィルしました。確認後に送信してください"],
["该名单项暂无官方 kind，待确认","This roster item has no official kind yet (pending review)","この項目には公式 kind がまだありません（確認待ち）"],
["hook 模式：仅审批事件可感知，澄清/结束状态待验证","Hook mode: only approval events are observable; clarification/end states pending verification","フックモード：承認イベントのみ検知可能。澄清/終了状態は検証待ち"],
["配置已启用","Config enabled","設定を有効にしました"],
["配置已停用","Config disabled","設定を無効にしました"],
["配置已删除","Config deleted","設定を削除しました"],
["该澄清请求已不在列表中","That clarification is no longer in the list","その澄清リクエストは一覧にありません"],
["kind 不能为空","kind cannot be empty","kind は必須です"],
["kind 已存在 / 已接入","kind already exists / is attached","kind は既に登録済みです"],
["attachMode 非法：仅支持 acp-connector 或 hook","Invalid attachMode: only acp-connector or hook are supported","attachMode が不正です：acp-connector または hook のみ対応"],
    ["回答已记录，但未送达：请在原会话窗口跟进该任务","Answer recorded, but not delivered — follow up in the original session window","回答は記録しましたが未達です — 元のセッション画面でフォローアップしてください"],
    ["未送达","Not delivered","未達です"],
    ["已回答","Answered","回答済み"],
["终端连接失败","Terminal connection failed","ターミナル接続に失敗しました"],
["查看会话","View session","セッションを表示"],
["疑似失联","stale (no heartbeat)","応答なし（疑い）"],
["会话详情","Session details","セッション詳細"],
["以当前会话为父创建新会话（默认不 fork，此为显式操作）","Create a child session from this one (no fork by default — this is explicit)","このセッションを親にする（既定はフォークなしの明示操作）"],
["已创建分叉会话","Forked session created","フォークセッションを作成しました"],
["该 Agent 类型无原生恢复命令，请在 Hub 内查看","This agent kind has no native resume command — view it in the Hub","この Agent にはネイティブ復帰コマンドがありません — Hub で表示してください"],
["任务","Tasks","タスク"],
["全托管派发：选 Agent → 派发任务 → 观察执行 → 审批放行 → 完成，全程不出 Hub（D13）。","Fully-managed dispatch: pick an agent → send the task → watch it run → approve → done, without leaving the Hub (D13).","完全管理のディスパッチ：Agent を選び → タスクを送り → 実行を観察 → 承認 → 完了。Hub から出ません（D13）。"],
["暂停派发","Pause dispatch","ディスパッチ停止"],
["恢复派发","Resume dispatch","ディスパッチ再開"],
["派发任务","Dispatch a task","タスクをディスパッチ"],
["任务描述…","Describe the task…","タスクの説明…"],
["派发 →","Dispatch →","ディスパッチ →"],
["任务台账","Task ledger","タスク台帳"],
["已暂停","Paused","一時停止中"],
["派发中…","Dispatching…","ディスパッチ中…"],
["任务已入队","Task queued","タスクをキューに入れました"],
["重试已入队","Retry queued","再試行をキューに入れました"],
["Agent 回话","Agent replies","Agent の応答"],
["已续轮同一会话","Turn sent to the same session","同じセッションにターンを送信しました"],
["任务描述","Task prompt","タスク内容"],
["已取消","Cancelled","キャンセルしました"],
["派发已暂停","Dispatch paused","ディスパッチを一時停止しました"],
["排队","queued","待機"],
["条任务","task(s)","件のタスク"],
["没有匹配的任务","No matching tasks","一致するタスクがありません"],
["已加载历史事件","History loaded","履歴を読み込みました"],
["未找到 CLI：请安装对应 Agent 命令行工具并加入 PATH","CLI not found — install the agent CLI and add it to PATH","CLI が見つかりません — Agent の CLI をインストールし PATH に追加してください"],
["尚未配置通知通道：请在设置中配置飞书或企业微信 webhook","No notification channel configured — set a Feishu or WeCom webhook in Settings","通知チャネルが未設定です — 設定で Feishu / WeCom Webhook を登録してください"],
["访问 token 已复制","Access token copied","アクセス トークンをコピーしました"],
["复制失败，请手动选择","Copy failed — select it manually","コピーできませんでした — 手動で選択してください"],
["已导出","Exported","エクスポートしました"],
["已导出已加载 N 条","Exported N loaded events","読み込み済み N 件をエクスポートしました"],
["已载入 N 条（上限 2000）","Loaded N events (cap 2000)","読み込み済み N 件（上限 2000）"],
["事件缓冲已达上限，更早的实时事件被丢弃","Event buffer cap reached — older live events are dropped","イベントバッファが上限に達し、古いライブイベントは削除されました"],
["已全部加载","All loaded","すべて読み込み済み"],
["清空并回到最新","Clear & back to latest","クリアして最新へ"],
["已回到最新事件","Timeline cleared — latest events shown","タイムラインをクリアし最新を表示しています"],
["导出 JSON","Export JSON","JSON をエクスポート"],
["导出 Markdown","Export Markdown","Markdown をエクスポート"],
["通知测试已发送","Test notification sent","テスト通知を送信しました"],
["飞书","Feishu","Feishu"],
["企业微信","WeCom","WeCom"],
["进程启动于","Process started","プロセス起動"],
["导出失败","Export failed","エクスポートに失敗しました"],
["疑似失联会话不可继续","Stale session cannot continue","応答なしのセッションは再開できません"],
["托管会话不可直接继续","Managed session cannot resume directly","管理セッションは直接再開できません"],
["全部类型","All types","すべての種類"],
["全部会话","All sessions","すべてのセッション"],
["状态","Status","状態"],
["工具调用","Tool call","ツール呼び出し"],
["工具结果","Tool result","ツール結果"],
["权限请求","Permission request","権限リクエスト"],
["权限决策","Permission decision","権限決定"],
["错误","Error","エラー"],
["导出 CSV","Export CSV","CSV をエクスポート"],
["加载更多","Load more","さらに読み込む"],
["已加载更多事件","More history loaded","履歴をさらに読み込みました"],
["更多操作","More actions","その他の操作"],
["复制 ID","Copy ID","ID をコピー"],
["复制入参","Copy input","入力をコピー"],
["入参已复制","Input copied","入力をコピーしました"],
["加载更早","Load earlier","前を読み込む"],
["已到会话起点","Start of session","会話の先頭です"],
["已加载 N 条","Loaded N","N 件読み込み済み"],
["ID 已复制","ID copied","ID をコピーしました"],
["快捷键仅在此页生效：↑/j 上一条、↓/k 下一条、1 放行一次、2 会话内放行、3 永久放行、4 拒绝。","Shortcuts work only here: ↑/j previous, ↓/k next, 1 allow once, 2 allow in session, 3 always allow, 4 reject.","ショートカットはこのページのみ：↑/j 前へ、↓/k 次へ、1 一度許可、2 セッション内許可、3 常時許可、4 拒否。"],
["本地控制台登录","Local console sign-in","ローカルコンソール login"],
["输入 daemon 启动时打印的一次性引导码。长期 token 保存在系统凭据管理器中，不会下发到浏览器。","Enter the one-time bootstrap code printed by the daemon. The long-lived token stays in the OS keyring and is never sent to the browser.","daemon 起動時に表示されるワンタイムコードを入力してください。長期 token は OS 資格情報マネージャーに保存され、ブラウザには送信されません。"],
["进入放行台","Open clearance desk","放行台を開く"],
["引导码无效或已使用","Bootstrap code is invalid or already used","起動コードが無効か使用済みです"],
["登录尝试过多，请稍后再试","Too many login attempts — try again shortly","ログイン試行が多すぎます。しばらくしてからお試しください"],
["会话已过期，请重新登录","Session expired; sign in again","セッションが期限切れです。再ログインしてください"],
["会话已失效：通常是 daemon 重启导致。请在运行 daemon 的终端查看新的引导码后重新登录。","Session no longer valid — usually a daemon restart. Check the daemon terminal for a fresh bootstrap code, then sign in again.","セッションが無効です（多くは daemon 再起動が原因）。daemon のターミナルで新しい起動コードを確認して再ログインしてください。"],
["会话已续期","Session renewed","セッションを更新しました"],
["规则","Rules","ルール"],
["审批记忆","Approval memory","承認メモリ"],
["审批审计","Approval audit","承認監査"],
["全部范围","All scopes","すべての範囲"],
["会话","Session","セッション"],
["始终","Always","常に"],
["搜索规则…","Search rules…","ルールを検索…"],
["导出规则","Export rules","ルールをエクスポート"],
["导出记忆","Export memory","メモリをエクスポート"],
["编辑","Edit","編集"],
["删除","Delete","削除"],
["允许","Allow","許可"],
["拒绝","Deny","拒否"],
["无匹配规则","No matching rules","一致するルールなし"],
["无匹配记忆","No matching approval memory","一致する承認メモリなし"],
["无审批记录","No approval audit records","承認監査記録なし"],
["编辑规则","Edit rule","ルールを編集"],
["编辑审批记忆","Edit approval memory","承認メモリを編集"],
["保存成功","Saved","保存しました"],
["规则已删除","Rule deleted","ルールを削除しました"],
["记忆已删除","Memory deleted","メモリを削除しました"],
["该请求已在其他窗口处理过，已同步最新结果","Handled in another window; latest result synced","別のウィンドウで処理済み。最新結果を同期しました"],
];
const KV = {
  en:{
    "nav.board":"Board","nav.desk":"Desk","nav.sessions":"Sessions","nav.tasks":"Tasks","nav.stream":"Stream","nav.rules":"Rules","nav.settings":"Settings","nav.terminal":"Terminal","brand.sub":"· Clearance",
    "set.agentConfigs":"Local agent integrations","set.rosterTop":"OpenRouter Top 7 roster","set.addAgentConfig":"Add config","set.addConfigSubmit":"Add config",
    "board.title":"Board overview","desk.title":"Clearance desk","desk.keys":"Keys work on this page only: ↑/k previous, ↓/j next, 1 allow once, 2 allow for session, 3 allow always, 4 deny.","sessions.title":"Sessions","stream.title":"Event stream","rules.title":"Allow rules","settings.title":"Settings",
    "panel.agents":"Agent roster","panel.pending":"Pending approvals","panel.recent":"Recent events","cont.title":"Continue this session",
    "board.sub":"Every agent on this machine — state, pending approvals and recent events on one screen.",
    "deny.cancel":"Cancel","deny.confirm":"Confirm rejection","deny.placeholder":"Reason (audit note)","deny.title":"Reject this request","deny.warn":"The tool call will not run after rejection. Your note goes into the audit trail.",
    "desk.sub":"Every permission request on this machine lands here.",
    "desk.keys":"Keys 1-4 decide, no mouse needed.",
    "empty.none":"No data yet",
    "roster.active":"Active only","roster.all":"All",
    "rules.sub":"Allow-in-session and Always-allow verdicts become rules that auto-allow matching requests; high-risk operations are never auto-allowed.",
    "sessions.sub":"Each agent may run many sessions. Cards carry tool-call and approval trails; Continue reaches the agent over the Hub bus.",
    "set.daemon":"Daemon address","set.daemonDesc":"API and WebSocket share the same token","set.lang":"UI language","set.langDesc":"Defaults to the browser language","set.token":"Console session","set.tokenDesc":"Short-lived token exchanged from the daemon bootstrap code; kept only in this tab session","set.version":"Version",
    "settings.sub":"Connection details and UI preferences for the local daemon.",
    "sl.connecting":"connecting…","stat.agents":"Agents","stat.daemon":"daemon","stat.pending":"Pending","stat.sessions":"Sessions",
    "stream.sub":"All agent events in time order; replayable within the daemon lifetime, durable audit in SQLite.",
    "tile.agents":"Connected agent types","tile.events":"Loaded events","tile.eventsN":"ring buffer cap 2000, no history","tile.pending":"Pending","tile.pendingN":"awaiting your call","tile.sessions":"Active sessions",
    "tasks.title":"Tasks","tasks.sub":"Fully-managed dispatch: pick an agent → send the task → watch it run → approve → done, without leaving the Hub (D13).",
    "tasks.pause":"Pause dispatch","tasks.resume":"Resume dispatch","tasks.dispatch":"Dispatch a task","tasks.promptPh":"Describe the task…","tasks.send":"Dispatch →","tasks.pickDir":"Pick folder…","tasks.recent":"Recent…","tasks.ledger":"Task ledger",
    "task.queued":"Queued","task.running":"Running","task.finished":"Finished","task.failed":"Failed","task.cancelled":"Cancelled","task.refresh":"Refresh",
    "stream.history":"Load history","term.hint":"Only claude_code / codex sessions work here; attach a session first if the list is empty.",
    "event.all":"All types","event.allSessions":"All sessions","event.task":"Task","event.status":"Status","event.toolCall":"Tool call","event.toolResult":"Tool result","event.permissionRequest":"Permission request","event.permissionResolved":"Permission decision","event.error":"Error","event.csv":"Export CSV","event.loadMore":"Load more","event.loadedMore":"More history loaded",
    "event.allLoaded":"All loaded","event.loadedN":"Loaded N events","event.cap2000":"Event buffer cap (2000) reached; older live events are dropped — use Load history to page the durable audit.","event.exportN":"Exported N loaded events","event.reset":"Clear & back to latest","event.resetDone":"Timeline cleared — showing the latest events",
    "rule.allScopes":"All scopes","rule.session":"Session","rule.always":"Always","rule.export":"Export rules","rule.panel":"Rules",
    "memory.export":"Export memory","memory.panel":"Approval memory","audit.panel":"Approval audit",
    "fs.title":"Choose working directory","fs.up":"Up","fs.choose":"Use this folder","fs.empty":"(no subfolders)",
    "set.notifyDesktop":"Desktop notifications",
    "set.notifyDesktopDesc":"Pop a browser notification for permission requests, failures and task completion",
    "set.notifyEnable":"Enable notifications",
    "set.notifyTask":"Task-completion notifications",
    "set.notifyTaskDesc":"Notify me when a task finishes",
    "set.notifyPush":"Push notifications (Service Worker)",
    "set.notifyPushDesc":"High-risk approvals and failures reach you even with every Hub tab closed",
    "set.notifyFeishu":"Feishu webhook",
    "set.notifyFeishuDesc":"Server-side push channel status (sent by the daemon)",
    "set.notifyTest":"Send test",
    "set.tokenCopy":"Copy","set.testAuto":"Auto","set.notifyWecom":"WeCom webhook","set.notifyWecomDesc":"Server-side push channel status (sent by the daemon)",
    "set.retention":"Session retention",
    "set.retentionDesc":"Sessions older than the retention window are purged automatically",
    "cont.title":"Continue this session",
    "cont.target":"Target session",
    "cont.placeholder":"Enter a new task…",
    "cont.cancel":"Cancel",
    "cont.send":"Send",
    "term.title":"Embedded terminal","term.sub":"xterm.js + ConPTY + WebSocket, interact directly with the session working directory inside the Hub (claude_code / codex only).","term.session":"Session:","term.clear":"Clear","term.focus":"Focus terminal","term.input":"Type command…","term.send":"Send",
    "edit.title":"Edit","edit.rule":"Edit rule","edit.memory":"Edit approval memory","edit.agent":"Agent","edit.tool":"Tool","edit.pattern":"Argument pattern","edit.scope":"Scope","edit.scopeSession":"Session","edit.scopeAlways":"Always","edit.decision":"Decision","edit.allow":"Allow","edit.deny":"Deny","edit.session":"Session ID (required for session scope)","edit.cancel":"Cancel","edit.save":"Save"
  },
  ja:{
    "nav.board":"ボード","nav.desk":"デスク","nav.sessions":"セッション","nav.tasks":"タスク","nav.stream":"履歴","nav.rules":"ルール","nav.settings":"設定","brand.sub":"· クリアランス",
    "set.agentConfigs":"ローカル Agent 連携","set.rosterTop":"OpenRouter Top 7 一覧","set.addAgentConfig":"設定を追加","set.addConfigSubmit":"設定を追加",
    "tasks.title":"タスク","tasks.sub":"完全管理のディスパッチ：Agent を選び → タスクを送り → 実行を観察 → 承認 → 完了。Hub から出ません（D13）。",
    "board.title":"全体ステータス","desk.title":"承認デスク","desk.keys":"キーはこのページのみ有効：↑/k 前へ、↓/j 次へ、1 一回許可、2 セッション内許可、3 常に許可、4 拒否。","sessions.title":"セッション","stream.title":"イベントストリーム","rules.title":"承認ルール","settings.title":"設定",
    "panel.agents":"Agent 一覧","panel.pending":"承認待ちリクエスト","panel.recent":"最近のイベント","cont.title":"このセッションを続行",
    "board.sub":"このマシンの全 Agent の状態・承認待ち・最近のイベントを一枚で。",
    "deny.cancel":"キャンセル","deny.confirm":"却下を確認","deny.placeholder":"理由（監査メモ）","deny.title":"このリクエストを却下","deny.warn":"却下するとツール呼び出しは実行されません。メモは監査記録に残ります。",
    "desk.sub":"このマシンの全承認リクエストがここに集まります。",
    "desk.keys":"キー 1-4 で判定、マウス不要。",
    "empty.none":"データなし",
    "roster.active":"稼働のみ","roster.all":"すべて",
    "rules.sub":"セッション内許可・常に許可の判定はルールになり、以後の同一要求を自動許可します。高リスクは決して自動許可されません。",
    "sessions.sub":"Agent ごとに複数セッションが並行できます。カードにはツール呼び出しと承認の履歴があります。「続行」は Hub バス経由で Agent へ届きます。",
    "set.daemon":"daemon アドレス","set.daemonDesc":"API と WebSocket は同一トークン","set.lang":"UI 言語","set.langDesc":"既定はブラウザ言語","set.token":"コンソール セッション","set.tokenDesc":"daemon の起動コードから交換した短命 token。このタブのみに保存されます","set.version":"バージョン",
    "settings.sub":"ローカル daemon の接続情報と UI 設定。",
    "sl.connecting":"接続中…","stat.agents":"Agent","stat.daemon":"daemon","stat.pending":"承認待ち","stat.sessions":"セッション",
    "stream.sub":"全 Agent のイベントを時系列で流します。daemon の生存中は遡れます。永続監査は SQLite。",
    "tile.agents":"接続済みエージェント種別","tile.events":"読み込み済みイベント","tile.eventsN":"リングバッファ上限 2000 件・履歴は含まない","tile.pending":"承認待ち","tile.pendingN":"判定が必要","tile.sessions":"稼働セッション",
    "tasks.pause":"ディスパッチ停止","tasks.resume":"ディスパッチ再開","tasks.dispatch":"タスクをディスパッチ","tasks.promptPh":"タスクの説明…","tasks.send":"ディスパッチ →","tasks.pickDir":"フォルダーを選択…","tasks.recent":"最近…","tasks.ledger":"タスク台帳",
    "task.queued":"待機中","task.running":"実行中","task.finished":"完了","task.failed":"失敗","task.cancelled":"キャンセル","task.refresh":"更新",
    "stream.history":"履歴を読み込む","term.hint":"claude_code / codex セッションのみ対応。リストが空なら先にセッションをアタッチしてください。",
    "event.all":"すべての種類","event.allSessions":"すべてのセッション","event.task":"タスク","event.status":"状態","event.toolCall":"ツール呼び出し","event.toolResult":"ツール結果","event.permissionRequest":"権限リクエスト","event.permissionResolved":"権限決定","event.error":"エラー","event.csv":"CSV をエクスポート","event.loadMore":"さらに読み込む","event.loadedMore":"履歴をさらに読み込みました",
    "event.allLoaded":"すべて読み込み済み","event.loadedN":"読み込み済み N 件","event.cap2000":"イベントバッファ上限（2000）に到達 — ライブの古いイベントは削除されます。永続監査は「履歴を読み込む」でページングしてください。","event.exportN":"読み込み済み N 件をエクスポートしました","event.reset":"クリアして最新へ","event.resetDone":"タイムラインをクリア — 最新イベントを表示中",
    "rule.allScopes":"すべての範囲","rule.session":"セッション","rule.always":"常に","rule.export":"ルールをエクスポート","rule.panel":"ルール",
    "memory.export":"メモリをエクスポート","memory.panel":"承認メモリ","audit.panel":"承認監査",
    "fs.title":"作業ディレクトリを選択","fs.up":"上位","fs.choose":"このフォルダーを使う","fs.empty":"(サブフォルダーなし)",
    "set.notifyDesktop":"デスクトップ通知",
    "set.notifyDesktopDesc":"権限リクエスト・失敗・タスク完了をブラウザ通知で知らせる",
    "set.notifyEnable":"通知を有効にする",
    "set.notifyTask":"タスク完了通知",
    "set.notifyTaskDesc":"タスク終了時に通知する",
    "set.notifyPush":"プッシュ通知（Service Worker）",
    "set.notifyPushDesc":"Hub のタブを全て閉じても高リスク承認と失敗が届きます",
    "set.notifyFeishu":"Feishu Webhook",
    "set.notifyFeishuDesc":"サーバー側プッシュ通知の状態（daemon が送信）",
    "set.notifyTest":"テスト送信",
    "set.tokenCopy":"コピー","set.testAuto":"自動","set.notifyWecom":"WeCom Webhook","set.notifyWecomDesc":"サーバー側プッシュ通知の状態（daemon が送信）",
    "set.retention":"セッション保持期間",
    "set.retentionDesc":"保持期間を過ぎたセッションは自動的に削除されます",
    "cont.title":"このセッションを再開",
    "cont.target":"対象セッション",
    "cont.placeholder":"新しいタスクを入力…",
    "cont.cancel":"キャンセル",
    "cont.send":"送信",
    "edit.title":"編集","edit.rule":"ルールを編集","edit.memory":"承認メモリを編集","edit.agent":"エージェント","edit.tool":"ツール","edit.pattern":"引数パターン","edit.scope":"範囲","edit.scopeSession":"セッション","edit.scopeAlways":"常に","edit.decision":"判定","edit.allow":"許可","edit.deny":"拒否","edit.session":"セッション ID（セッション範囲では必須）","edit.cancel":"キャンセル","edit.save":"保存"
  },
};
const DICT = {en:{}, ja:{}, "zh-CN":{}};
// Dynamic data-i18n keys set by openEditor have no static markup snapshot.
DICT["zh-CN"]["edit.rule"] = "编辑规则";
DICT["zh-CN"]["edit.memory"] = "编辑审批记忆";
// P0-2: dynamically re-keyed buttons (dataset.i18n swaps) must round-trip back
// to Chinese too — localize() falls back to the captured zh text otherwise and
// resurrects「加载历史」after the button already reached「已全部加载」.
DICT["zh-CN"]["stream.history"] = "加载历史";
DICT["zh-CN"]["event.loadMore"] = "加载更多";
DICT["zh-CN"]["event.allLoaded"] = "已全部加载";
DICT["zh-CN"]["event.loadedMore"] = "已加载更多事件";
DICT.en["已重新派发任务"] = "Task re-dispatched in the same workspace";
DICT.ja["已重新派发任务"] = "同じワークスペースでタスクを再投入しました";
for (const r of ROWS){ DICT.en[r[0]]=r[1]; DICT.ja[r[0]]=r[2]; }
for (const k in KV.en){ DICT.en[k]=KV.en[k]; DICT.ja[k]=KV.ja[k]; }
DICT.en["紧凑布局"]="Compact layout"; DICT.en["舒适布局"]="Comfortable layout";
DICT.ja["紧凑布局"]="コンパクト表示"; DICT.ja["舒适布局"]="ゆったり表示";
const ZH_TITLE = "AgentTarmac · 放行台";
const LANGS = ["zh-CN","en","ja"];
let lang = "zh-CN";
try {
  const saved = localStorage.getItem("tarmac.lang");
  const nav = (navigator.language||"").toLowerCase();
  if (saved && LANGS.includes(saved)) lang = saved;
  else if (nav.startsWith("ja")) lang = "ja";
  else if (nav.startsWith("en")) lang = "en";
} catch(e){}
const t = s => DICT[lang][s] || s;

/* i18n 原文快照：DICT["zh-CN"] 为空，旧的 localize() 会把中文文本替换成
   英/日之后无法还原（切回中文仍是外文）。启动时记下中文原文，localize()
   每次都从原文出发翻译，保证三语任意来回切换都正确。 */
const I18N_SRC = new WeakMap();
function captureI18NSource(){
  for (const el of $$("[data-i18n]")){
    if (!el.dataset.i18nZh) el.dataset.i18nZh = el.textContent;
    const k = el.dataset.i18n;                       // 中文原文也登记为 zh-CN 词条
    if (k && !DICT["zh-CN"][k]) DICT["zh-CN"][k] = el.dataset.i18nZh;
  }
  for (const el of $$("[data-i18n-ph]")){
    if (!el.dataset.i18nPhZh) el.dataset.i18nPhZh = el.placeholder;
    const k = el.dataset.i18nPh;
    if (k && !DICT["zh-CN"][k]) DICT["zh-CN"][k] = el.dataset.i18nPhZh;
  }
  const walk = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
  while (walk.nextNode()){
    const n = walk.currentNode;
    if (n.nodeValue && !I18N_SRC.has(n)) I18N_SRC.set(n, n.nodeValue);
  }
}
captureI18NSource();

function localize(){
  document.documentElement.lang = lang;
  document.documentElement.dataset.lang = lang;
  document.title = lang === "zh-CN" ? ZH_TITLE : t(ZH_TITLE);
  const walk = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
  const nodes = [];
  while (walk.nextNode()) nodes.push(walk.currentNode);
  for (const n of nodes){
    if (!n.nodeValue || !n.nodeValue.trim()) continue;
    const p = n.parentElement;
    if (!p || /^(SCRIPT|STYLE|CODE|TEXTAREA)$/.test(p.tagName)) continue;
    if (p.closest("[data-no-i18n]") || p.closest("[data-i18n],[data-i18n-ph]")) continue;
    const src = I18N_SRC.get(n) || n.nodeValue;      // 始终以中文原文为基准
    const key = src.trim();
    const to = DICT[lang][key];
    n.nodeValue = to ? src.replace(key, to) : src;    // 中文时即还原原文
  }
  for (const el of $$("[data-i18n]")){
    const k = el.dataset.i18n;
    const zh = el.dataset.i18nZh || el.textContent;
    el.textContent = DICT[lang][k] || zh;
  }
  for (const el of $$("[data-i18n-ph]")){
    const k = el.dataset.i18nPh;
    const zh = el.dataset.i18nPhZh || el.placeholder;
    el.placeholder = DICT[lang][k] || zh;
  }
  for (const el of $$("[data-lang-set]")){
    el.classList.toggle("on", el.dataset.langSet === lang);
  }
  $("#langBtn").textContent = lang === "zh-CN" ? "中" : lang === "en" ? "EN" : "JA";
}
function setLang(l){
  lang = l;
  try { localStorage.setItem("tarmac.lang", l); } catch(e){}
  localize(); renderAll(); if (typeof S.connUp === "boolean") setConn(S.connUp);
}

/* ---------- state ---------- */
// P2-9: the deep link the operator F5'd on, captured before any render can
// overwrite the hash (startConsole/renderQueue call updateHash eagerly).
const BOOT_HASH = location.hash;
const S = {
  events: [], sessions: [], agents: [], rules: [],
  agentConfigs: [], agentRoster: [],
  clarifications: new Map(),      // requestId -> clarification payload/status
  notifiedSessionEnds: new Set(), // sessionId + status -> notified once
  pending: new Map(),     // request_id -> payload
  resolvedIds: new Set(), // keeps replays from resurrecting stale entries
  confirmArm: new Set(),  // allow_always double-confirm (decision B)
  tasks: [], tasksPaused: false, toolCallsBySession: {}, eventsBySession: {},
  sessionCursor: {}, sessionEventsDone: {}, sessionExpanded: {},
  selected: null,
  denyFor: null,
  rosterFilter: "all",
  taskFilter: "all",
  eventHistoryLoaded: false,
  eventCursor: "",
  eventHasMore: false,
  eventFilterType: "all",
  eventFilterSession: "all",
  notifyFeishuConfigured: null,
  notifyFeishuTail: "",
  notifyWecomConfigured: null,
  notifyWecomTail: "",
  notifyTaskCompletion: null,
  vapidPublicKey: "",
  pushSupported: null,
  memory: [], approvals: [],
  wsSeq: 0, wsEverConnected: false, wsReconnectPending: false,
  termInit: false,
  seenEventKeys: new Set(),
  rulesFilter: {q:"", scope:"all"},
  bc: null, tabId: (crypto.randomUUID ? crypto.randomUUID() : String(Date.now()) + Math.random()),
};

// pairFailureMessage must be visible and locatable (#authError/#pairState) for
// screenshot verification of V6 (rebind) and V1/V2 (pair failure/retry).
function pairFailureMessage(code, raw){
  if (code === "rebound") return t("已在其他设备重新绑定，请重新扫码");
  return "自动配对失败：" + (raw || code || "未知错误");
}
function showPairNotice(message, retry){
  // Write ONLY #pairState. Delegating to showAuth() duplicated the message:
  // showAuth fills #authError and this function then filled #pairState with
  // the same string — two visible lines (V6 real-device finding). #authError
  // stays reserved for the bootstrap-login form.
  const state = $("#pairState");
  if (state) state.textContent = message;
  const row = $("#pairRetryRow");
  if (row) row.classList.toggle("hidden", !retry);
}
function handleRebind(message){
  bridgeCall("clearSecret");
  // Show the rebind notice first; defer rescan so the message is readable and
  // screenshot-verifiable (V6). Native requestRescan replaces the WebView.
  showPairNotice(message || "已在其他设备重新绑定，请重新扫码", false);
  setTimeout(() => bridgeCall("requestRescan"), 1800);
}
async function tryAutoPair(){
  if (pairPromise) return pairPromise;
  pairPromise = (async () => {
    const secret = pairSecret();
    if (!secret) return {ok:false, reason:"no_secret"};
    let r, body = {};
    // Boot runs through this fetch before any UI exists; a frozen network
    // stack must not hang it forever (R6-F2). Abort surfaces as the
    // {reason:"network"} failure below.
    const pairCtl = new AbortController();
    const pairTo = setTimeout(() => pairCtl.abort(), 15000);
    try {
      r = await fetch(BASE + "/api/auth/pair", {
        method:"POST", headers:{"Content-Type":"application/json"},
        body:JSON.stringify({secret}), signal: pairCtl.signal
      });
      try { body = await r.json() || {}; } catch(e){}
    } catch(e){
      return {ok:false, reason:"network", message:"自动配对失败：" + (e && e.message ? e.message : "网络错误")};
    } finally { clearTimeout(pairTo); }
    if (!r.ok){
      if (body.code === "rebound") return {ok:false, reason:"rebound"};
      return {ok:false, reason:"http", message:pairFailureMessage(body.code || "", body.error || String(r.status))};
    }
    if (!body.token) return {ok:false, reason:"http", message:"自动配对失败：服务端未返回 token"};
    storeSession(body.token);
    // V3/R6-F2: every re-pair caller (api() 401 path, WS handshake-failure
    // path) has already dropped the console socket before pairing. Reconnect
    // here or the UI recovers HTTP but sits on 「已断开」 WS forever — the
    // exact V3 retest symptom after the manual tap triggered a re-pair.
    wsRetry = 0;
    try { connect(); } catch(e){}
    return {ok:true, token:body.token};
  })();
  try { return await pairPromise; }
  finally { pairPromise = null; }
}

/* ---------- api ---------- */
async function api(path, opts, allowPairRetry){
  const o = Object.assign({headers:{}}, opts||{});
  o.headers["Authorization"] = "Bearer " + TOKEN;
  if (o.idempotencyKey) o.headers["Idempotency-Key"] = o.idempotencyKey;
  if (opts && opts.body && !o.headers["Content-Type"]) o.headers["Content-Type"] = "application/json";
  // R6-F2: a vendor-frozen network stack after backgrounding can leave fetch
  // hanging indefinitely — initialLoad's awaits then never resolve,
  // startConsole()/connect() never run, and the page sticks at 「连接中…」
  // with no socket to recover. Bound every API call; the failure path
  // (toast + continue) already exists in the callers.
  const apiCtl = new AbortController();
  const apiTo = setTimeout(() => apiCtl.abort(), 15000);
  let r;
  try {
    r = await fetch(BASE + path, Object.assign({}, o, {signal: o.signal || apiCtl.signal}));
  } finally { clearTimeout(apiTo); }
  // A phone client recovers a revoked daemon session with its long-lived
  // pairing secret; desktop clients keep the existing bootstrap-code flow.
  // The allowPairRetry flag bounds recovery to one retry per API call.
  if (r.status === 401 && !allowPairRetry && path !== "/api/auth/pair" && path !== "/api/auth/session" && path !== "/api/auth/refresh" && pairSecret()) {
    TOKEN = ""; persistToken(null);
    dropConsoleSocket();
    const res = await tryAutoPair();
    if (res.ok) return api(path, opts, true);
    if (res.reason === "rebound") handleRebind();
    else showAuth(res.message || sessionExpiredText());
  } else if (r.status === 401 && path !== "/api/auth/session" && path !== "/api/auth/refresh") {
    TOKEN = ""; persistToken(null);
    dropConsoleSocket();
    showAuth(sessionExpiredText());
  }
  if (!r.ok) {
    let msg = path + " -> " + r.status;
    let body = null;
    try { body = await r.json(); if (body && body.error) msg = String(body.error); } catch(e){}
    const err = new Error(msg);
    err.status = r.status;
    err.body = body;
    err.code = (body && body.code) || ""; // P2-10 ③: localize by code
    err.hint = (body && body.hint) || "";     // #18: server-side next step
    throw err;
  }
  return r.json();
}

function broadcastLocal(kind, payload){
  try { if (S.bc) S.bc.postMessage({kind, payload: payload || {}, source: S.tabId, at: Date.now()}); } catch(e){}
}
function setupCrossTabSync(){
  if (!("BroadcastChannel" in window)) return;
  try {
    S.bc = new BroadcastChannel("agenthub-console");
    S.bc.onmessage = ev => {
      const m = ev.data || {};
      if (!m.kind || m.source === S.tabId) return;
      if (m.kind === "rules.changed" || m.kind === "approval-memory.changed") {
        refreshRules(); refreshApprovalMemory(); refreshApprovals();
      } else if (m.kind === "permission.resolved") {
        refreshPending(); refreshRules(); refreshApprovalMemory(); refreshApprovals();
      } else if (m.kind === "tasks.changed") {
        refreshTasks();
      } else if (m.kind === "auth.claim") {
        // A sibling tab just logged in with the bootstrap code — adopt its
        // session instead of sitting on the overlay (PRD P0-3 acceptance #1).
        if (!TOKEN && m.payload && m.payload.token){ storeSession(m.payload.token); initialLoad(); }
      } else if (m.kind === "auth.rotated") {
        // The rotating tab shared its fresh token; adopt it and restart the
        // renewal countdown instead of racing a second rotation.
        if (m.payload && m.payload.token && m.payload.token !== TOKEN){
          TOKEN = m.payload.token; persistToken(TOKEN); restartRenewalTimer();
        }
      }
    };
  } catch(e){ S.bc = null; }
}
function refreshPending(){
  api("/api/permission-requests?outcome=pending").then(j => {
    const next = new Map();
    for (const r of (j.permissionRequests || [])) next.set(r.requestId, pendingFromDTO(r));
    // REST is authoritative for known ids: it carries capabilities.deducible,
    // so a replayed pre-restart request gets downgraded to view-only even if
    // a replayed frame.out card already sat in memory with decision buttons.
    // Entries only the WS knows about (push/refresh race) are kept.
    for (const [id, card] of S.pending.entries()) if (!next.has(id)) next.set(id, card);
    S.pending = next; if (!S.selected || !S.pending.has(S.selected)) S.selected = [...S.pending.keys()][0] || null; renderAll();
  }).catch(() => {});
}

/* pendingFromDTO maps a /api/permission-requests row (P0-1 DTO parity) to the
   pending-card shape; deducible=false renders 信息不完整 · 仅可查看. */
function pendingFromDTO(r){
  const cap = r.capabilities || {};
  return {request_id:r.requestId, tool:r.toolName, command:r.command || r.mainArg || r.commandPattern,
    risk:r.risk, reason:r.reason, session_id:r.sessionId,
    question:r.question || "", task_prompt:r.taskPrompt || "",
    session_title:r.sessionTitle || "", session_cwd:r.sessionCwd || "",
    recent_messages:Array.isArray(r.recentMessages) ? r.recentMessages : [],
    options:Array.isArray(r.options) ? r.options : [],
    capabilities:cap.deducible ? ["answerable"] : [],
    ts:r.createdAt ? r.createdAt * 1000 : undefined};
}

/* ---------- local console auth ---------- */
let authCooldownTimer = null;
function authThrottleText(n){
  if (lang === "ja") return `ログイン試行が多すぎます。${n} 秒後に再試行してください`;
  if (lang === "en") return `Too many login attempts — retry in ${n}s`;
  return `登录尝试过多，请在 ${n} 秒后重试`;
}
function clearAuthCooldown(){
  if (authCooldownTimer){ clearInterval(authCooldownTimer); authCooldownTimer = null; }
  const input = $("#authCode"), btn = $("#btnAuthSubmit");
  if (input) input.disabled = false;
  if (btn) btn.disabled = false;
}
function startAuthCooldown(seconds){
  clearAuthCooldown();
  const input = $("#authCode"), btn = $("#btnAuthSubmit"), err = $("#authError");
  if (!input || !btn || !err || seconds < 1) return;
  const until = Date.now() + seconds * 1000;
  input.disabled = true; btn.disabled = true;
  const tick = () => {
    const left = Math.max(0, Math.ceil((until - Date.now()) / 1000));
    if (left === 0){ clearAuthCooldown(); err.textContent = ""; return; }
    err.textContent = authThrottleText(left);
  };
  tick();
  authCooldownTimer = setInterval(tick, 1000);
}
function showAuth(message){
  const overlay = $("#authOverlay");
  if (!overlay) return;
  overlay.classList.remove("hidden");
  const err = $("#authError");
  if (err) err.textContent = message || "";
  // #pairState is owned by showPairNotice (pair-specific retry/rebind).
  // Writing the same message into both elements duplicated the notice (V6).
  const row = $("#pairRetryRow");
  if (row) row.classList.add("hidden");
  const input = $("#authCode");
  if (input) setTimeout(() => input.focus(), 30);
}
function hideAuth(){
  const overlay = $("#authOverlay");
  if (overlay) overlay.classList.add("hidden");
}
function storeSession(token){
  TOKEN = token;
  persistToken(token);
  clearAuthCooldown();
  hideAuth();
}
// sessionExpiredText: the 401 overlay must be actionable, not a dead end —
// daemon restarts invalidate browser sessions by design, so the fix is a new
// bootstrap code from the daemon terminal (PRD P0-3 acceptance #3).
function sessionExpiredText(){
  return t("会话已失效：通常是 daemon 重启导致。请在运行 daemon 的终端查看新的引导码后重新登录。");
}
async function consoleLogin(code){
  const r = await fetch(BASE + "/api/auth/session", {
    method:"POST", headers:{"Content-Type":"application/json"},
    body:JSON.stringify({code:String(code||"").trim()})
  });
  let body = {};
  try { body = await r.json(); } catch(e){}
  if (!r.ok){
    const err = new Error(body.error || t("引导码无效或已使用"));
    err.status = r.status;
    err.retryAfter = Number(body.retry_after_seconds) || Number(r.headers.get("Retry-After")) || 0;
    err.code = body.code || "";
    throw err;
  }
  storeSession(body.token);
  // Tell token-less sibling tabs (opened before login) to adopt this session.
  broadcastLocal("auth.claim", {token: body.token});
  await initialLoad();
}
async function renewConsoleSession(){
  if (!TOKEN) return false;
  // Single-rotator lock: with N tabs open only one performs the rotation;
  // the rest adopt the broadcast fresh token. The server-side 60s grace
  // window covers any residual race (PRD P0-3 acceptance #2/#4).
  const lockAt = Number(localStorage.getItem("agenthub.rotating") || 0);
  if (lockAt && Date.now() - lockAt < 8000) return false;
  localStorage.setItem("agenthub.rotating", String(Date.now()));
  try {
    const r = await fetch(BASE + "/api/auth/refresh", {method:"POST", headers:{Authorization:"Bearer " + TOKEN}});
    if (r.status === 401){
      TOKEN = ""; persistToken(null);
      dropConsoleSocket();
      showAuth(sessionExpiredText());
      return false;
    }
    if (!r.ok) return false;
    const body = await r.json();
    storeSession(body.token);
    broadcastLocal("auth.rotated", {token: body.token});
    restartRenewalTimer();
    return true;
  } catch(e){ return false; }
  finally { localStorage.removeItem("agenthub.rotating"); }
}
function restartRenewalTimer(){
  if (S.renewTimer) clearInterval(S.renewTimer);
  S.renewTimer = setInterval(renewConsoleSession, Math.max(60_000, (BOOT.sessionTTL || 28800) * 1000 - 300_000));
}

// friendlyError maps known backend error strings to localized, actionable
// messages instead of leaking raw English into the console (PM-REVIEW P1-9).
function friendlyError(err){
  // P2-10: a deserialized error object without .message used to stringify as
  // "[object Object]" — show its JSON instead of the placeholder.
  let raw = (err && err.message) || "";
  if (!raw && err && typeof err === "object"){
    try { raw = JSON.stringify(err); } catch(e){ raw = String(err); }
  } else if (!raw) raw = String(err || "");
  // P2-10 ③: stable server codes localize before any prose matching.
  const code = (err && err.code) || "";
  if (code === "conflict" || code === "rule_exists") return t("操作冲突：对象状态已变化，请刷新后重试") + "（" + raw + "）";
  if (code === "agent_config_kind_required") return "kind 不能为空";
  if (code === "agent_config_kind_exists") return "kind 已存在 / 已接入";
  if (code === "agent_config_invalid_attach_mode") return "attachMode 非法：仅支持 acp-connector 或 hook";
  if (/kind.*(empty|required)/i.test(raw) || /kind.*为空/.test(raw)) return "kind 不能为空";
  if (/kind.*(exists|duplicate|already)/i.test(raw) || /kind.*(已存在|已接入|重复)/.test(raw)) return "kind 已存在 / 已接入";
  if (/attach.?mode.*(invalid|unsupported)/i.test(raw) || /attachMode.*非法/.test(raw)) return "attachMode 非法：仅支持 acp-connector 或 hook";
  // #18: auth failures say what to do next (the daemon sends code + hint).
  if (code === "auth_missing" || code === "auth_invalid"){
    return t("控制台会话已失效：请重新登录，或用手机重新扫码配对") + (err.hint ? "：" + err.hint : "");
  }
  if (code === "rebound") return t("已在其他设备重新绑定：请重新扫码");
  if (code === "terminal_unavailable") return t("该会话当前无法打开终端") + "：" + raw;
  if (code === "fork_not_continuable") return t("分叉副本无法继续") + "：" + raw;
  if (/CLI not found in PATH/i.test(raw)) return t("未找到 CLI：请安装对应 Agent 命令行工具并加入 PATH") + "（" + raw + "）";
  if (/failed to fetch|networkerror|load failed|err_(connection|network)|network request failed/i.test(raw)) return t("连不上 AgentTarmac 服务：请确认电脑上的 daemon 正在运行，且手机与电脑网络互通");
  // P2-10 ②: name the actual startup flags — the settings page has no
  // webhook entry, so pointing there was a dead end.
  if (/no webhook notifier configured/i.test(raw)) return t("未配置通知通道：请用 -feishu-webhook 或 -wecom-webhook 参数启动 daemon 后重试") + "（README · 通知配置）";
  if (/too many login attempts/i.test(raw)) return t("登录尝试过多，请稍后再试");
  // #18: an unmapped error still carries the daemon's hint when there is one.
  if (err && err.hint && raw.indexOf(err.hint) < 0) return raw + "（" + err.hint + "）";
  return raw;
}

// downloadExport uses the existing server export endpoint with the console
// token; the browser cannot attach Authorization on a plain link click.
async function downloadExport(sessionId, format){
  try {
    const r = await fetch(BASE + "/api/sessions/" + encodeURIComponent(sessionId) + "/export?format=" + encodeURIComponent(format), {
      headers: {Authorization: "Bearer " + TOKEN}
    });
    if (!r.ok) throw new Error("export -> " + r.status);
    const blob = await r.blob();
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = "agenttarmac-session-" + sessionId + "." + (format === "md" ? "md" : "json");
    document.body.appendChild(a); a.click(); a.remove();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
    toast(t("已导出"));
  } catch(e){ toast(t("导出失败") + "：" + friendlyError(e)); }
}

/* ---------- ws ---------- */
let ws = null, wsRetry = 0;
// Cooldown for the WS-triggered re-pair path (see connect().onclose, V3).
let lastWsPairAt = 0;
// dropConsoleSocket tears down a stale authenticated socket when the browser
// session is revoked or expires. Without this the old socket keeps receiving
// private events even after the UI has returned to the login overlay.
function dropConsoleSocket(){
  if (!ws) return;
  const old = ws; ws = null;
  try { old.onclose = null; old.onerror = null; old.onmessage = null; old.close(); } catch(e){}
  setConn(false);
}
// WS reconnect (R6-F1): a daemon restart must not strand a loaded console.
let wsReconnectScheduled = false;
// __agenthubWake (R6-F2): vendor battery managers (ColorOS et al.) silently
// drop a backgrounded WebView's TCP connection, so onclose never fires and
// the page sits on a half-open socket until the user backgrounds/foregrounds
// again. MainActivity.onResume() calls this: kill the dead socket, reconnect
// with lastSeq replay, and pull full state so nothing is missed.
window.__agenthubWake = function(){
  try { dropConsoleSocket(); } catch(e){}
  S.wsReconnectPending = S.wsEverConnected;
  connect();
  try {
    rebuildLedger(); refreshApprovals(); refreshTasks(); loadEventHistory(true);
  } catch(e){}
};
// R6-F2 companion for the cases where the page SURVIVES backgrounding (no
// WebView reload, so onResume's native wake may land on a healthy-looking
// but dead socket, and browsers/desktop have no native wake at all): when
// the tab becomes visible again and the socket is gone or closing, rebuild
// it immediately instead of waiting out the backoff timer.
document.addEventListener("visibilitychange", () => {
  if (document.visibilityState !== "visible" || !TOKEN) return;
  if (!ws || ws.readyState === WebSocket.CLOSED || ws.readyState === WebSocket.CLOSING) {
    ws = null; wsRetry = 0;
    S.wsReconnectPending = S.wsEverConnected;
    connect();
    try { rebuildLedger(); refreshApprovals(); loadEventHistory(true); } catch(e){}
  }
});
function connect(){
  if (!TOKEN) return;
  const url = BASE ? ((location.protocol === "https:" ? "wss://" : "ws://") + location.host + BASE + "/ws") : (BOOT.addr || ("ws://" + location.host + "/ws"));
  if (ws && (ws.readyState === WebSocket.OPEN || ws.readyState === WebSocket.CONNECTING)) return;
  const wasReconnect = S.wsEverConnected;
  const sep = url.includes("?") ? "&" : "?";
  const socket = new WebSocket(url + sep + "token=" + encodeURIComponent(TOKEN) + "&lastSeq=" + encodeURIComponent(String(S.wsSeq || 0)));
  ws = socket;
  let gotHello = false;
  // R6-F2 watchdog: a handshake stuck in CONNECTING (vendor-frozen network
  // stack after backgrounding, dead relay tunnel) never fires onclose, and
  // the readyState guard above treats CONNECTING as healthy — the page sits
  // at 「连接中…」 forever. If no hello arrives within 12s of dialing, force
  // the socket down; onclose then schedules a normal backoff reconnect.
  const watchdog = setTimeout(() => { if (ws === socket && !gotHello) { try { socket.close(); } catch(e){} } }, 12000);
  const scheduleReconnect = () => { if (!wsReconnectScheduled) { wsReconnectScheduled = true; setTimeout(() => { wsReconnectScheduled = false; connect(); }, Math.min(8000, 500 * (++wsRetry))); } };
  socket.onopen = () => { wsRetry = 0; wsReconnectScheduled = false; S.wsReconnectPending = wasReconnect; setConn(true); };
  socket.onclose = () => {
    if (ws !== socket) return;
    clearTimeout(watchdog);
    setConn(false);
    if (S.wsEverConnected) S.wsReconnectPending = true;
    // V3: a daemon switch (same hubID, fresh instance) invalidates the
    // console token. HTTP recovers via api()'s 401→re-pair, but the WS used
    // to retry the dead token forever. If the socket died before hello and a
    // pairing secret exists, re-pair first — tryAutoPair reconnects on
    // success. The 10s cooldown keeps a down daemon from turning every
    // backoff cycle into a pair storm.
    if (!gotHello && pairSecret() && Date.now() - lastWsPairAt > 10000) {
      lastWsPairAt = Date.now();
      tryAutoPair().then(res => {
        if (res.reason === "rebound") { handleRebind(); return; }
        if (!res.ok) scheduleReconnect(); // ok path: tryAutoPair re-connected
      });
      return;
    }
    scheduleReconnect();
  };
  socket.onerror = () => { socket.close(); };
  socket.onmessage = ev => {
    if (ws !== socket) return;
    let m; try { m = JSON.parse(ev.data); } catch(e){ return; }
    if (m && Number.isFinite(Number(m.seq))) S.wsSeq = Math.max(S.wsSeq, Number(m.seq));
    if (m && m.type === "hello") {
      gotHello = true; clearTimeout(watchdog);
      setConn(true);
      // A daemon switch/restart presents a fresh event ring whose watermark
      // can be BELOW our lastSeq (V3: stale-high lastSeq made the new daemon
      // replay nothing). Rebase so the next reconnect replays correctly.
      const cur = Number(m.current_seq != null ? m.current_seq : m.seq);
      if (Number.isFinite(cur) && cur >= 0 && cur < S.wsSeq) S.wsSeq = cur;
      const reconnect = S.wsReconnectPending;
      S.wsReconnectPending = false; S.wsEverConnected = true;
      if (reconnect) {
        // Full ledger rebuild first (pending/events/sessions/rules + render):
        // a daemon switch must not leave the old instance's 待放行 on screen.
        rebuildLedger();
        refreshApprovalMemory(); refreshApprovals(); refreshTasks();
        refreshAgentConfigs(); // O1: 已连接/未连接 pill tracks the live bridge
        loadEventHistory(true);
      } else { refreshRules(); refreshApprovalMemory(); refreshApprovals(); }
      return;
    }
    if (m && m.type === "rules.changed") { refreshRules(); refreshApprovalMemory(); }
    if (m && m.type === "approval-memory.changed") refreshApprovalMemory();
    if (m && (m.type === "clarification_request" || m.type === "clarification.request")){
      const p = m.params || m.payload || {};
      const c = {
        requestId: p.requestId || m.requestId || "",
        sessionId: p.sessionId || m.sessionId || "",
        agentKind: p.agentKind || m.agentKind || m.agent_kind || "",
        question: p.question || m.question || "",
        cwd: p.cwd || m.cwd || "",
      };
      if (c.requestId) onClarification(c);
    }
    const e = wsToEvent(m);
    if (e) { e.event_id = m.event_id || e.event_id || (m.seq ? "ws_" + m.seq : ""); e.seq = m.seq || 0; onEvent(e, false); }
  };
}
// wsToEvent converts this daemon's WS envelope into the spec-shaped UIEvent
// (mirroring exactly what the server-side event ring records).
function wsToEvent(m){
  if (!m || !m.type) return null;
  const ts = (m.ts || Date.now()/1000|0) * 1000;
  if (m.type === "hello") { setConn(true); return null; }
  if (m.type === "frame.error") return {ts, type:"error", payload:{message:(m.method||"") + ": " + (m.error||"")}};
  if (m.type === "permission.resolved"){
    if (m.applied === false) return null;
    return {ts, type:"permission_resolved", payload:{
      request_id: m.requestId,
      outcome: m.outcome === "approved" ? "allowed_once" : "rejected",
      decided_by: "hub",
      rule_scope: m.decision === "allow_session" ? "session" : (m.decision === "allow_always" || m.decision === "reject_always") ? "always" : "none",
    }};
  }
  if (m.type === "session/update"){
    const p = m.params || m.payload || {};
    return {ts, type:"status", agent:m.agentKind ? {kind:m.agentKind} : undefined,
      session_id:p.sessionId || p.session_id || "",
      payload:{state: mapState(p.status, p.isComplete), status:p.status, isComplete:p.isComplete,
        content:p.content, summary:p.summary || p.content, plan:p.plan}};
  }
  // O3 (PRD v0.5): the bridge broadcasts a dedicated session_end envelope per
  // terminal status. Map it onto a status event that keeps the RAW status so
  // notifySessionEnd can match its whitelist (mapState folds closed/completed
  // into "finished", which previously silenced completed/closed sessions).
  if (m.type === "session_end"){
    return {ts, type:"status", agent:m.agentKind ? {kind:m.agentKind} : undefined,
      session_id:m.sessionId || "",
      payload:{state: mapState(m.status, true), status:m.status, isComplete:true,
        content:m.summary, summary:m.summary}};
  }
  // O4 (PRD v0.5): resolution marker broadcast on the answer path. Supports
  // both the WS broadcast envelope and the UIEvent ring replay shape.
  if (m.type === "clarification_resolved"){
    const p = m.payload || {};
    return {ts, type:"clarification_resolved", session_id:m.sessionId || p.sessionId || "",
      payload:{request_id: m.requestId || p.requestId || "", delivered: m.delivered !== false && p.delivered !== false, answer: m.answer || p.answer || ""}};
  }
  if (m.type === "agent.request") return {ts, type:"task", payload:{action:"dispatch", method:m.method, request_id:m.requestId}};
  if (m.type === "agent.response") return {ts, type:"task", payload:{action:"finished", request_id:m.requestId}};
  if (m.type === "task.event"){ return m.event || null; } // live task events (R2-F2)
  if (m.type === "task.refresh"){ return null; }
  if (m.type === "frame.in"){
    const p = m.params || {};
    if (m.method === "tool_result") return {ts, type:"tool_result", agent:{kind:m.agentKind}, session_id:p.sessionId, payload:{tool:p.name, call_id:p.toolCallId}};
    return null; // tool_call outcomes & status transitions arrive via frame.out
  }
  if (m.type === "frame.out"){
    const p = m.params || {};
    const ag = m.agentKind ? {kind:m.agentKind} : undefined; // R4-F2 attribution
    if (m.method === "session/request_permission") return {ts, type:"permission_request", agent:ag, session_id:p.sessionId, payload:{
      request_id: p.requestId, tool: p.name, command: p.mainArg || p.commandPattern, risk: p.risk, reason: p.reason, capabilities:["answerable"],
      question: p.question, task_id: p.taskId || p.task_id, task_prompt: p.taskPrompt || p.task_prompt,
      session_title: p.sessionTitle || p.session_title, session_cwd: p.sessionCwd || p.session_cwd,
      recent_messages: p.recentMessages || p.recent_messages || [], options: p.options || []}};
    if (m.method === "session/update") return {ts, type:"status", agent:ag, session_id:p.sessionId, payload:{state: mapState(p.status, p.isComplete), status:p.status, isComplete:p.isComplete, content:p.content, summary:p.summary || p.content, plan:p.plan}};
    if (m.method === "tool_call/approved" || m.method === "tool_call/rejected")
      return {ts, type:"tool_call", agent:ag, session_id:p.sessionId, payload:{tool:p.name, call_id:p.toolCallId, action: m.method === "tool_call/approved" ? "approved" : "rejected"}};
    return null;
  }
  return null;
}
function setConn(up){
  const el = $("#slConn"); if (!el) return;
  S.connUp = up;
  el.removeAttribute("data-i18n"); // live status: language re-renders must not reset it
  el.textContent = up ? t("已连接") : t("已断开");
  el.style.color = up ? "var(--green)" : "var(--red)";
}

/* ---------- ingest ---------- */
function eventDedupeKey(e){
  const p = e && e.payload || {};
  if (p.request_id) return "request:" + e.type + ":" + p.request_id + ":" + (p.outcome || "");
  if (p.call_id) return "call:" + e.type + ":" + p.call_id;
  if (p.task_id) return "task:" + e.type + ":" + p.task_id + ":" + (p.action || "");
  if (e && e.event_id) return "id:" + e.event_id;
  return [e && e.type || "", e && e.session_id || "", e && e.ts || "", JSON.stringify(p).slice(0,180)].join("|");
}
function onEvent(e, replay){
  const key = eventDedupeKey(e);
  if (key && S.seenEventKeys.has(key)) return;
  if (key) S.seenEventKeys.add(key);
  e._ts = Date.parse(e.ts) || Date.now();
  S.events.push(e);
  if (S.events.length > 2000){
    S.events = S.events.slice(-2000);
    // P0-2 acceptance #3: the cap is visible, not silent.
    renderTimeline();
    toast(t("事件缓冲已达上限，更早的实时事件被丢弃"));
  }

  if (e.type === "permission_request"){
    const p = e.payload || {};
    if (!(replay && S.resolvedIds.has(p.request_id))){
      S.pending.set(p.request_id, Object.assign({}, p, {agent: e.agent, session_id: e.session_id, ts: e.ts}));
      if (!S.selected) S.selected = p.request_id;
      if (!replay){
        toast(t("待放行") + ": " + (p.tool || ""));
        // Android thin client: heads-up system notification (clarify pull).
        // Desktop browsers without the bridge just get the in-app toast.
        try {
          const br = window.AgentHubBridge;
          if (!br) console.log("AgentTarmac: no bridge, skipping notify");
          else if (!br.notifyApproval) console.log("AgentTarmac: bridge lacks notifyApproval");
          else {
            console.log("AgentTarmac: calling notifyApproval for " + p.request_id);
            br.notifyApproval(JSON.stringify({
              requestId: p.request_id, tool: p.tool || "", risk: p.risk || "",
              command: p.command || "", reason: p.reason || "",
            }));
          }
        } catch(err){ console.log("AgentTarmac: notifyApproval failed: " + err); /* bridge hiccups must never break the queue */ }
      }
    }
  } else if (e.type === "permission_resolved"){
    const p = e.payload || {};
    S.resolvedIds.add(p.request_id);
    try {
      const br = window.AgentHubBridge;
      if (br && br.cancelApproval) br.cancelApproval(p.request_id);
    } catch(err){ /* same: notification cleanup is best-effort */ }
    S.confirmArm.delete(p.request_id);
    if (S.pending.delete(p.request_id) && S.selected === p.request_id){
      S.selected = [...S.pending.keys()][0] || null;
    }
    // Approval memory changes on the server; refresh the rules view so it
    // does not stay stale until a manual page reload (PM-REVIEW P1-3).
    if (p.rule_scope === "session" || p.rule_scope === "always") refreshRules();
  } else if (e.type === "clarification_resolved"){
    // O4 (PRD v0.5): the answer landed via another client (phone) or an
    // older path — fold the marker into the open card instead of leaving a
    // stale, still-answerable clarification in the queue.
    const c = S.clarifications.get(e.payload?.request_id || e.payload?.requestId || "");
    if (c && !c.answered){
      c.answered = true;
      c.delivered = e.payload?.delivered !== false;
      c.result = c.delivered ? t("回答已提交") : t("回答已记录，但未送达：请在原会话窗口跟进该任务");
      renderQueue(); renderCounts(); renderStatusline();
    }
    } else if (e.type === "status"){
      upsertSessionFromEvent(e);
      // A clarification is only actionable while its session still awaits
      // input. If the session resumes or reaches a terminal state (e.g. the
      // agent gave up, or another client answered), drop the stale card
      // immediately instead of waiting for a reload — reload already filters
      // these via rawStatus/awaiting_input.
      const sid = e.session_id || "";
      const rawSt = e.payload && e.payload.status || "";
      if (sid && rawSt && rawSt !== "awaiting_input"){
        let dismissed = false;
        for (const [rid, c] of S.clarifications){
          if (c.sessionId === sid && !c.answered){
            S.clarifications.delete(rid);
            if (S.selectedClarification === rid) S.selectedClarification = null;
            dismissed = true;
          }
        }
        if (dismissed){
          if (!S.selectedClarification) S.selectedClarification = [...S.clarifications.keys()][0] || null;
          toast(t("会话已不再等待输入，待确认的澄清已收起"));
        }
      }
      if (!replay) notifySessionEnd(e);
  } else if (e.type === "task" && e.payload && e.payload.task_id){
    refreshTasks();
  }
  // Live tail (session control C-6): while a session detail is expanded and
  // its persisted stream was fetched, real-time events append to it so the
  // talk bubbles / event tail stream without a re-fetch.
  if (!replay && e.session_id && Array.isArray(S.eventsBySession[e.session_id])){
    S.eventsBySession[e.session_id].push(e);
  }
  if (!replay) maybeNotify(e);
  renderAll();
}

function upsertSessionFromEvent(e){
  const p = e.payload || {};
  const id = e.session_id || p.session_id || "";
  if (!id) return;
  let s = S.sessions.find(x => x.id === id);
  if (!s){
    s = {id, kind: (e.agent && e.agent.kind) || "", instance: INSTANCE,
         cwd: "", state: "", last: e.ts, created: e.ts};
    S.sessions.push(s);
  }
  if (p.state) s.state = p.state;
  if (p.status) s.rawStatus = p.status;
  if (p.cwd) s.cwd = p.cwd;
  if (p.origin) s.origin = p.origin;
  if (p.parent_session_id) s.parent = p.parent_session_id;
  s.last = e._ts || Date.now();
}

/* ---------- render ---------- */
const AGENT_LABEL = {claude_code:"Claude Code", codex:"Codex", dsh:"DSH", gemini_cli:"Gemini CLI", opencode:"OpenCode", cursor:"Cursor"};
const label = k => AGENT_LABEL[k] || k || "—";
const fmtTime = ts => { if (!ts) return ""; const d = new Date(ts); return isNaN(d) ? "" : d.toLocaleTimeString("zh-CN",{hour12:false}); };
// mapState adapts this daemon's session statuses onto the spec 7-state machine.
const mapState = (st, done) => done || st === "completed" || st === "closed" ? "finished"
  : st === "running" ? "running"
  : st === "awaiting_approval" ? "waiting_approval"
  : st === "awaiting_input" ? "waiting_approval"
  : st === "failed" ? "failed" : "idle";
// P1-4 state dictionary: the single place that maps the backend's raw state
// values onto localized pill labels (zh/EN/JA). A new backend state only
// needs one row here; unknown states fall back to the raw value.
const STATE_LABEL = {
  queued:           ["排队中", "Queued", "実行待ち"],
  running:          ["运行中", "Running", "実行中"],
  waiting_approval: ["待放行", "Awaiting approval", "承認待ち"],
  finished:         ["已完成", "Finished", "完了"],
  failed:           ["失败", "Failed", "失敗"],
  cancelled:        ["已取消", "Cancelled", "キャンセル済み"],
  dead:             ["失联", "Unreachable", "応答なし"],
  awaiting_input:   ["等待输入", "Awaiting input", "入力待ち"],
};
const stateLabel = st => { const r = STATE_LABEL[st]; return r ? t(r[0]) : (st || "—"); };
const kindOf = (agent, sessionID) => (agent && agent.kind)
  || ((S.sessions.find(x => x.id === sessionID) || {}).kind) || "";
const pillFor = st => {
  const m = {running:"s-running", waiting_approval:"s-waiting_approval", dead:"s-dead", failed:"s-failed",
             idle:"s-idle", finished:"s-finished", starting:"s-starting", cancelled:"s-cancelled",
             queued:"s-idle", awaiting_input:"s-waiting_approval"};
  return `<span class="pill ${m[st]||""}"><span class="dot"></span>${esc(stateLabel(st))}</span>`;
};

function renderAll(){ renderCounts(); renderQueue(); renderBoard(); renderSessions(); renderTasks(); renderTimeline(); renderRules(); renderApprovalMemory(); renderApprovals(); renderNotify(); renderStatusline(); renderAgentConfigs(); }

async function refreshTasks(){
  try {
    const j = await api("/api/tasks");
    S.tasks = j.tasks || [];
    S.tasksPaused = !!j.paused;
    renderTasks();
  } catch(e){ console.error("refreshTasks:", e); }
}

const TASK_ACTION = {
  queued:   ["任务台账", ""],
  running:  ["任务台账", ""],
  finished: ["任务完成", ""],
  failed:   ["会话失败", ""],
  cancelled:["已取消", ""],
};

function renderTasks(){
  const b = $("#taskBody");
  if (!b) return;
  const pauseBtn = $("#btnQueuePause"), resumeBtn = $("#btnQueueResume");
  if (pauseBtn && resumeBtn){
    pauseBtn.classList.toggle("on", S.tasksPaused);
    resumeBtn.classList.toggle("on", !S.tasksPaused);
    pauseBtn.disabled = S.tasksPaused;
    resumeBtn.disabled = !S.tasksPaused;
    pauseBtn.setAttribute("aria-pressed", String(S.tasksPaused));
    resumeBtn.setAttribute("aria-pressed", String(!S.tasksPaused));
  }
  const banner = $("#pauseBanner");
  if (banner){
    banner.classList.toggle("hidden", !S.tasksPaused);
    if (S.tasksPaused){
      const queued = S.tasks.filter(x => x.state === "queued").length;
      banner.textContent = t("派发已暂停") + " · " + t("排队") + " " + queued + " " + t("条任务");
    }
  }
  // Paused dispatch must be visible in the form, not just in a button colour.
  ["#btnTaskDispatch", "#task-prompt", "#task-kind", "#task-cwd", "#btnPickCwd"].forEach(sel => {
    const el = $(sel); if (el) el.disabled = S.tasksPaused;
  });
  // P1-4: filter on the backend's RAW state value — the dropdown options are
  // raw values, and mapping first (queued→idle) made 排队中 match nothing.
  const rows = S.taskFilter === "all" ? S.tasks
    : S.tasks.filter(x => (x.state || "queued") === S.taskFilter);
  // P2-9 ③: html-cache guard — unchanged content is never rebuilt, so the
  // row-flash animation survives unrelated WS traffic.
  const html = !rows.length
    ? `<div class="empty">${esc(t(S.tasks.length ? "没有匹配的任务" : "暂无数据"))}</div>`
    : rows.map(taskRowHTML).join("");
  if (b.__lastHtml === html) return;
  b.__lastHtml = html;
  b.innerHTML = html;
}

function taskRowHTML(task){
  const st = task.state || "queued";
  const actions = [];
  if (st === "failed" || st === "cancelled") actions.push(`<button class="btn" data-action="taskRetry" data-id="${esc(task.id)}" title="${esc(t("重试"))}">↻</button>`);
  if (st === "queued" || st === "running") actions.push(`<button class="btn" data-action="taskCancel" data-id="${esc(task.id)}">${esc(t("取消任务"))}</button>`);
  if (task.sessionId) actions.push(`<a href="#" class="linkbtn" data-action="openSession" data-id="${esc(task.sessionId)}">${esc(t("查看会话"))}</a>`);
  actions.push(`<details class="id-more"><summary title="${esc(t("更多操作"))}">⋯</summary><div class="id-more-menu"><code class="id-full">${esc(task.id)}</code><button class="btn" data-action="copyId" data-id="${esc(task.id)}">${esc(t("复制 ID"))}</button></div></details>`);
  // Inline answer summary (user request 2026-11-14: 任务行直接看到回话结果).
  const ans = task.sessionId ? (S.sessions.find(x => x.id === task.sessionId) || {}).answer || "" : "";
  const ansLine = (ans && (st === "finished" || st === "failed")) ? `
      <div class="t2" style="color:var(--fg)" title="${esc(ans)}">↳ ${esc(ans.replace(/\s+/g, " ").slice(0, 140))}${ans.length > 140 ? "…" : ""}</div>` : "";
  return `
  <div class="row" data-task-id="${esc(task.id)}">
    <div class="grow">
      <div class="t1" title="${esc(task.id)}">${esc(shortId(task.id))}${task.prompt ? " · " + esc(Array.from(String(task.prompt)).slice(0, 60).join("") + (Array.from(String(task.prompt)).length > 60 ? "…" : "")) : ""}</div>
      <div class="t2">${esc(label(task.agentKind))} · ${esc(task.cwd||"")}${(task.error && (st === "failed" || st === "cancelled")) ? " · " + esc(task.error) : ""}</div>
      ${ansLine}
    </div>
    ${pillFor(mapTaskState(st))}
    <span class="strip-time">${esc(fmtTime((task.startedAt || task.createdAt || 0) * 1000))}</span>
    <span style="display:flex;gap:6px;flex:0 0 auto">${actions.join("")}</span>
  </div>`;
}

// mapTaskState renders the task state with the spec pills (finished green,
// failed red, running green, queued idle).
function mapTaskState(st){
  switch(st){
    case "queued": return "queued";
    case "running": return "running";
    case "finished": return "finished";
    case "failed": return "failed";
    case "cancelled": return "cancelled"; // vibe-trial R2-F1: was rendered as idle
    case "dead": return "dead";
    case "awaiting_input": return "awaiting_input";
    default: return "idle";
  }
}

// Everything on the 放行台 that still needs a human decision: pending tool
// approvals plus unanswered clarifications. Answered clarification cards
// stay visible as a record but no longer count as actionable.
function pendingActionCount(){
  let n = S.pending.size;
  for (const c of S.clarifications.values()) if (!c.answered) n++;
  return n;
}
function renderCounts(){
  const p = pendingActionCount();
  $("#stPending").textContent = p;
  $("#tilePending").textContent = p;
  $("#navBadge").textContent = p;
  $("#navBadge").classList.toggle("hidden", p === 0);
  $("#stSessions").textContent = S.sessions.length;
  $("#tileSessions").textContent = S.sessions.filter(s => {
    const st = effectiveState(s);
    return st === "running" || st === "waiting_approval";
  }).length;
  $("#tileEvents").textContent = S.events.length;
  const kinds = new Set([...S.sessions.map(s => s.kind), ...S.agents.map(a => a.kind)].filter(Boolean));
  $("#stAgents").textContent = kinds.size;
  $("#tileAgents").textContent = kinds.size;
  $("#tileAgentsN").textContent = [...kinds].map(label).join(" · ") || "—";
  $("#tileSessionsN").textContent = t("总会话") + " " + S.sessions.length;
  updateRosterSeg();
}

function renderStatusline(){
  const kinds = [...new Set([...S.agents.map(a => a.kind)].filter(Boolean))].map(label).join("/");
  $("#slAgent").textContent = kinds || "—";
  $("#slState").textContent = t("待放行") + " " + pendingActionCount() + " · " + t("会话") + " " + S.sessions.length;
}

function updateRosterSeg(){
  $$("[data-roster]").forEach(b => b.classList.toggle("on", b.dataset.roster === S.rosterFilter));
}

function renderQueue(){
  const box = $("#queue");
  const list = [...S.pending.values()];
  const clarifications = [...S.clarifications.values()];
  const html = !list.length && !clarifications.length
    ? `<div class="empty">${esc(t("放行队列已清空 · 新请求会即时出现在这里"))}</div>`
    : clarifications.map(clarificationHTML).join("") + list.map(r => stripHTML(r)).join("");
  // P2-9 ②③: rebuild only on real change; keep focus, caret and scroll so
  // rapid j/k navigation and typing never lose their place.
  if (box.__lastHtml === html){ updateHash(); return; }
  const active = document.activeElement;
  const activeId = (active && box.contains(active) && active.dataset && active.dataset.id) || "";
  const activeClarificationId = (active && box.contains(active) && active.dataset && active.dataset.clarificationId) || "";
  const scroll = box.scrollTop;
  box.innerHTML = html;
  box.__lastHtml = html;
  box.scrollTop = scroll;
  if (activeClarificationId){
    const el = box.querySelector(`[data-clarification-id="${CSS.escape(activeClarificationId)}"] textarea`);
    if (el){ try { el.focus({preventScroll:true}); } catch(e){} }
  } else if (activeId){
    const el = box.querySelector(`[data-id="${CSS.escape(activeId)}"]`);
    if (el){ try { el.focus({preventScroll:true}); } catch(e){} }
  }
  updateHash();
}

// Human-readable labels for ACP permission option kinds; unknown kinds fall
// back to the raw kind string instead of protocol ids like "opt1".
const OPT_LABEL = {
  allow_once: "本次放行",
  allow_session: "会话内放行",
  allow_always: "永久放行",
  reject_once: "拒绝一次",
  reject_always: "永久拒绝"
};

function clarificationHTML(c){
  const sel = S.selectedClarification === c.requestId;
  const agent = label(c.agentKind || "");
  const q = c.question || "";
  // R10 (PRD v0.5): the head pill reflects the answer lifecycle, not a
  // permanent "待确认" — answered cards show 已回答, and an answer that never
  // reached the agent shows the honest 未送达 state with a warn result line.
  const pill = c.answered
    ? (c.delivered === false
        ? `<span class="pill s-failed"><span class="dot"></span>${esc(t("未送达"))}</span>`
        : `<span class="pill s-finished"><span class="dot"></span>${esc(t("已回答"))}</span>`)
    : `<span class="pill s-waiting_approval"><span class="dot"></span>${esc(t("待确认"))}</span>`;
  const result = c.result
    ? `<div class="clarification-result ${c.delivered === false ? "warn" : ""}">${esc(c.result)}</div>` : "";
  const input = c.answer
    ? `<div class="strip-context"><div><span class="strip-label">${esc(t("回答"))}</span><div class="strip-context-line">${esc(c.answer)}</div></div></div>` : "";
  const actions = c.answered
    ? `<div class="clarification-result ${c.delivered === false ? "warn" : ""}">${esc(c.result || (c.delivered ? t("回答已提交") : t("回答已记录，但未送达：请在原会话窗口跟进该任务")))}</div>`
    : `<textarea class="clarification-input" data-clarification-input="${esc(c.requestId)}" placeholder="${esc(t("输入回答…"))}" data-no-i18n>${esc(c.answer || "")}</textarea>
       <div class="modal-actions"><button class="btn primary" data-action="submitClarification" data-id="${esc(c.requestId)}">${esc(t("提交"))}</button></div>`;
  return `
  <div class="strip clarification-card ${sel ? "sel" : ""}" data-clarification-id="${esc(c.requestId)}" tabindex="0" role="group">
    <div class="strip-head">
      <span class="strip-id" title="${esc(c.requestId)}">#${esc(String(c.requestId).replace(/^clr_/,"").slice(0,6))}</span>
      <span class="strip-tool">${esc(agent)} · 需要澄清</span>
      ${pill}
      <span class="strip-time">${esc(fmtTime(c.ts))}</span>
    </div>
    ${q ? `<div class="strip-context"><div><span class="strip-label">${esc(t("需要澄清"))}</span><div class="strip-context-line">${esc(q)}</div></div></div>` : ""}
    <div class="strip-meta">${esc(c.sessionId || "")}${c.cwd ? "  ·  " + esc(c.cwd) : ""}</div>
    ${input}
    ${actions}
  </div>`;
}

// stripHTML renders an approval card on the clearance desk.
function stripHTML(r){
  const sel = S.selected === r.request_id;
  const tool = r.tool || "";
  const cmd = r.command || "";
  const cap = (r.capabilities || []);
  const answerable = cap.includes("answerable");
  const risk = r.risk || "low";
  const sess = S.sessions.find(x => x.id === r.session_id);
  const armed = S.confirmArm.has(r.request_id);
  const question = r.question || "";
  const taskPrompt = r.task_prompt || "";
  const sessionTitle = r.session_title || (sess && sess.title) || "";
  const recent = Array.isArray(r.recent_messages) ? r.recent_messages : [];
  const opts = Array.isArray(r.options) ? r.options : [];
  const ctxRows = [];
  if (question) ctxRows.push(`<div><span class="strip-label">${esc(t("用户问题"))}</span><div class="strip-context-line">${esc(question)}</div></div>`);
  if (taskPrompt && taskPrompt !== question) ctxRows.push(`<div><span class="strip-label">${esc(t("任务描述"))}</span><div class="strip-context-line">${esc(taskPrompt)}</div></div>`);
  if (sessionTitle) ctxRows.push(`<div><span class="strip-label">${esc(t("近期会话"))}</span><div class="strip-context-line">${esc(sessionTitle)}</div></div>`);
  if (recent.length){
    ctxRows.push(`<div><span class="strip-label">${esc(t("近期会话"))}</span><ul class="strip-recent">${recent.slice(-4).map(x => `<li>${esc((x && x.text) || "")}</li>`).join("")}</ul></div>`);
  }
  if (opts.length){
    ctxRows.push(`<div><span class="strip-label">${esc(t("Agent 给出的选项"))}</span><div class="opt-row">${opts.map(o => {
      const k = String(o.kind||"").toLowerCase();
      const name = o.name && o.name !== o.kind ? String(o.name) : "";
      return `<span class="opt-chip ${esc(k)}">${esc(t(OPT_LABEL[k] || k))}${name ? " · " + esc(name) : ""}</span>`;
    }).join("")}</div></div>`);
  }
  return `
  <div class="strip ${sel ? "sel" : ""}" data-id="${esc(r.request_id)}" tabindex="0" role="button"
       aria-selected="${sel}" aria-label="${esc(tool)}">
    <div class="strip-head">
      <span class="strip-id" title="${esc(r.request_id)}">#${esc(String(r.request_id||"").replace(/^pr_/,"").slice(0,6))}</span>
      <span class="strip-tool">${esc(label(kindOf(r.agent, r.session_id)))} · ${esc(tool)}</span>
      <span class="risk ${risk}">${esc(risk)}</span>
      ${pillFor("waiting_approval")}
      <span class="strip-time">${esc(fmtTime(r.ts))}</span>
    </div>
    ${cmd ? `<div class="strip-cmd">${esc(cmd)}</div>` : ""}
    ${r.reason ? `<div class="strip-meta">${esc(r.reason)}</div>` : ""}
    <div class="strip-meta">${esc(r.session_id || "")}${sess && sess.cwd ? "  ·  " + esc(sess.cwd) : (r.session_cwd ? "  ·  " + esc(r.session_cwd) : "")}  ·  <a href="#" class="linkbtn" data-action="openSession" data-id="${esc(r.session_id || "")}">${esc(t("查看会话"))}</a></div>
    ${ctxRows.length ? `<div class="strip-context">${ctxRows.join("")}</div>` : ""}
    ${answerable ? `<div class="dec-row">
      <button class="dec allow" data-dec="allow" data-id="${esc(r.request_id)}">
        <span class="k"><span class="keynum">1</span>${esc(t("放行一次"))}</span>
        <span class="d">${esc(t("只允许这一次"))}</span>
      </button>
      <button class="dec session" data-dec="allowSession" data-id="${esc(r.request_id)}">
        <span class="k"><span class="keynum">2</span>${esc(t("本会话放行"))}</span>
        <span class="d">${esc(t("本会话内同类操作不再询问"))}</span>
      </button>
      <button class="dec always ${armed ? "arm" : ""}" data-dec="allowAlways" data-id="${esc(r.request_id)}">
        <span class="k"><span class="keynum">3</span>${esc(armed ? t("再次点击确认") : t("永久放行"))}</span>
        <span class="d">${esc(t("以后同类操作都不再询问 · 需二次确认"))}</span>
      </button>
      <button class="dec deny" data-dec="deny" data-id="${esc(r.request_id)}">
        <span class="k"><span class="keynum">4</span>${esc(t("拒绝"))}</span>
        <span class="d">${esc(t("本次不执行 · 可填写原因供记录"))}</span>
      </button>
    </div>` : `<div class="strip-meta" style="margin-top:8px"><strong>${esc(t("信息不完整 · 仅可查看"))}</strong> · ${esc(t("该请求来自重启前，需回到原窗口处理"))}</div>`}
  </div>`;
}

function onClarification(c){
  if (!c || !c.requestId) return;
  c.ts = c.ts || new Date().toISOString();
  S.clarifications.set(c.requestId, c);
  S.selectedClarification = c.requestId;
  toast(t("需要澄清") + ": " + (c.question || c.requestId).slice(0, 60));
  try {
    const bridge = window.AgentHubBridge;
    if (typeof bridge !== "undefined" && typeof bridge.notifyClarification === "function"){
      bridge.notifyClarification(JSON.stringify({
        requestId:c.requestId, sessionId:c.sessionId || "", agentKind:c.agentKind || "",
        question:c.question || "", cwd:c.cwd || "",
      }));
    }
  } catch(err){ /* bridge hiccups must never break the queue */ }
  renderQueue(); renderCounts(); renderStatusline();
}

async function submitClarification(requestId){
  const c = S.clarifications.get(requestId);
  if (!c || c.answered || c.submitting) return;
  const box = $("#queue [data-clarification-id='" + CSS.escape(requestId) + "'] textarea");
  const answer = box ? box.value.trim() : "";
  if (!answer){ toast(t("请输入回答")); return; }
  c.submitting = true;
  c.answer = answer;
  renderQueue();
  try {
    const j = await api("/api/clarifications/" + encodeURIComponent(requestId) + "/answer",
      {method:"POST", body: JSON.stringify({answer}), idempotencyKey: "clarification-answer-" + requestId + "-" + crypto.randomUUID()});
    c.answered = true;
    c.delivered = j && j.delivered !== false;
    c.result = c.delivered ? t("回答已提交") : t("回答已记录，但未送达：请在原会话窗口跟进该任务");
    toast(c.result);
  } catch(e){
    c.result = friendlyError(e);
    toast(c.result);
  }
  c.submitting = false;
  renderQueue(); renderCounts(); renderStatusline();
}

function notifySessionEnd(e){
  const p = e.payload || {};
  // O3 (PRD v0.5): judge on the RAW backend status. p.state is mapState's
  // folded value ("finished"), which is not in the whitelist and used to
  // swallow completed/closed sessions.
  const status = p.status || "";
  const complete = p.isComplete === true || p.is_complete === true;
  if (!complete && !["completed", "failed", "closed"].includes(status)) return;
  const sessionId = e.session_id || p.sessionId || "";
  const agentKind = (e.agent && e.agent.kind) || p.agentKind || "";
  const dedupeKey = String(sessionId) + "|" + String(status);
  if (S.notifiedSessionEnds.has(dedupeKey)) return;
  S.notifiedSessionEnds.add(dedupeKey);
  try {
    const bridge = window.AgentHubBridge;
    if (typeof bridge !== "undefined" && typeof bridge.notifySessionEnd === "function"){
      // O7: cap at the notification boundary as well. A live frame.out
      // status event carries the full content and reaches this function
      // before the already-capped session_end envelope, so relying on the
      // server-side envelope alone leaked long output into the notification.
      // Cap by code points (surrogate-pair safe): 120 + ellipsis.
      const raw = String(p.content || p.summary || "").trim();
      const chars = Array.from(raw);
      const summary = chars.length > 120 ? chars.slice(0, 120).join("") + "…" : raw;
      bridge.notifySessionEnd(JSON.stringify({sessionId, status, agentKind, summary}));
    }
  } catch(err){ /* bridge hiccups must never break event rendering */ }
}

function agentConfigError(err){
  const code = (err && err.code) || "";
  const raw = (err && err.message) || "";
  if (code === "kind_required" || code === "agent_config_kind_required") return "kind 不能为空";
  if (code === "kind_exists" || code === "agent_config_kind_exists" || code === "duplicate") return "kind 已存在 / 已接入";
  if (code === "attach_mode_invalid" || code === "invalid_attach_mode" || code === "agent_config_invalid_attach_mode") return "attachMode 非法：仅支持 acp-connector 或 hook";
  if (/kind.*(empty|required)/i.test(raw) || /kind.*为空/.test(raw)) return "kind 不能为空";
  if (/kind.*(exists|duplicate|already)/i.test(raw) || /kind.*(已存在|已接入|重复)/.test(raw)) return "kind 已存在 / 已接入";
  if (/attach.?mode.*(invalid|unsupported)/i.test(raw) || /attachMode.*非法/.test(raw)) return "attachMode 非法：仅支持 acp-connector 或 hook";
  return friendlyError(err);
}

async function toggleAgentConfig(kind, enabled){
  try {
    await api("/api/agent-configs/" + encodeURIComponent(kind),
      {method:"PUT", body: JSON.stringify({enabled:!!enabled}), idempotencyKey:"agent-config-toggle-" + kind + "-" + Date.now()});
    toast(t(enabled ? "配置已启用" : "配置已停用"));
    refreshAgentConfigs();
  } catch(e){ toast(agentConfigError(e)); }
}

async function deleteAgentConfig(kind){
  if (!window.confirm("确认删除配置 " + kind + "？")) return;
  try {
    await api("/api/agent-configs/" + encodeURIComponent(kind),
      {method:"DELETE", idempotencyKey:"agent-config-del-" + kind + "-" + crypto.randomUUID()});
    toast(t("配置已删除"));
    refreshAgentConfigs();
  } catch(e){ toast(agentConfigError(e)); }
}

// O5 (v0.5): attachMode field linkage — connector mode shows connectCommand,
// hook mode shows hookEvent plus the approvals-only caveat.
function syncCfgMode(){
  const mode = $("#cfgAttachMode");
  if (!mode) return;
  const acp = mode.value === "acp-connector";
  const lc = $("#labelCfgConnect"), lh = $("#labelCfgHook"), hint = $("#cfgModeHint");
  if (lc) lc.style.display = acp ? "" : "none";
  if (lh) lh.style.display = acp ? "none" : "";
  if (hint) hint.style.display = acp ? "none" : "";
}

// O6 (v0.5): prefill the config form from a verified roster row. Prefill only
// — the operator reviews and submits, so no config is ever created silently.
function prefillAgentConfig(i){
  const r = S.agentRoster[i];
  if (!r) return;
  if (r.status === "pending"){ toast(t("待确认，暂不提供官方接入命令")); return; }
  if (!r.kind){ toast(t("该名单项暂无官方 kind，待确认")); return; }
  $("#cfgKind").value = r.kind;
  $("#cfgDisplayName").value = r.name || "";
  $("#cfgAttachMode").value = r.attachMode || "acp-connector";
  $("#cfgConnectCommand").value = r.connectCommand || "";
  $("#cfgHookEvent").value = r.hookEvent || "";
  if ($("#cfgEnabled")) $("#cfgEnabled").checked = true;
  syncCfgMode();
  try { const form = $("#agentConfigForm"); if (form && form.scrollIntoView) form.scrollIntoView({behavior:"smooth", block:"center"}); } catch(err){}
  try { $("#cfgKind").focus(); } catch(err){}
  toast(t("已预填官方接入信息，确认后提交"));
}

function renderAgentConfigs(){
  const cfgBody = $("#agentConfigBody"), rosterBody = $("#agentRosterBody");
  if (cfgBody){
    const rows = S.agentConfigs.map(c => {
      const unverified = c.status === "unverified";
      const status = unverified ? `<span class="pill tag-unverified"><span class="dot"></span>事件暂不能被感知</span>`
        : `<span class="pill"><span class="dot"></span>${esc(c.status || "—")}</span>`;
      // O1 (v0.5): 登记(config 行) ≠ 接入(agent 进程在线). The pill reads the
      // live bridge registry via /api/agent-configs .connected.
      const conn = c.connected
        ? `<span class="pill s-running"><span class="dot"></span>${esc(t("已连接"))}</span>`
        : `<span class="pill tag-pending"><span class="dot"></span>${esc(t("未连接"))}</span>`;
      return `
      <div class="row">
        <div class="grow">
          <div class="t1">${esc(c.displayName || c.kind)} <span class="strip-id">${esc(c.kind)}</span></div>
          <div class="t2">${esc(c.attachMode || "—")}${c.connectCommand ? " · " + esc(c.connectCommand) : ""}${c.hookEvent ? " · " + esc(c.hookEvent) : ""}</div>
        </div>
        ${conn}
        ${status}
        <button class="btn tgl ${c.enabled ? "on" : ""}" data-action="toggleAgentConfig" data-kind="${esc(c.kind)}" aria-pressed="${c.enabled ? "true" : "false"}" title="${esc(t("启用=允许该 kind 的事件进入提示链路；实际接入仍需运行连接命令"))}">${c.enabled ? "停用" : "启用"}</button>
        <button class="linkbtn" data-action="delAgentConfig" data-kind="${esc(c.kind)}">删除</button>
      </div>`;
    }).join("");
    cfgBody.innerHTML = rows || `<div class="empty-inline">暂无数据</div>`;
  }
  if (rosterBody){
    const rows = S.agentRoster.map((r, i) => {
      const pending = r.status === "pending";
      const status = pending ? `<span class="pill tag-pending"><span class="dot"></span>待确认</span>`
        : `<span class="pill"><span class="dot"></span>${esc(r.status || "—")}</span>`;
      // O6 (v0.5): verified rows offer a one-click prefill into the config
      // form below; pending rows (pi/Strix, N1) stay honest — the tap gives
      // an explicit toast ("no official command yet") instead of prefilling.
      // Must stay tappable: a disabled button shows nothing on touch devices
      // (audit acc-b: disabled title is hover-only, acceptance ② needs a tip).
      const prefill = pending
        ? `<button class="btn" data-action="rosterPrefill" data-idx="${i}" title="${esc(t("待确认，暂不提供官方接入命令"))}">${esc(t("添加配置"))}</button>`
        : `<button class="btn" data-action="rosterPrefill" data-idx="${i}">${esc(t("添加配置"))}</button>`;
      return `
      <div class="row">
        <div class="grow"><div class="t1">${esc(r.name || "")}</div></div>
        <span class="sdesc">${esc(r.tokens || "—")}</span>
        <span class="sdesc">${esc(r.ratio || "—")}</span>
        <span class="sdesc">${esc(r.attach || "—")}</span>
        ${status}
        ${prefill}
      </div>`;
    }).join("");
    rosterBody.innerHTML = rows || `<div class="empty-inline">暂无数据</div>`;
  }
}

async function refreshAgentConfigs(){
  try {
    const j = await api("/api/agent-configs");
    S.agentConfigs = Array.isArray(j.configs) ? j.configs : [];
    S.agentRoster = Array.isArray(j.roster) ? j.roster : [];
    renderAgentConfigs();
  } catch(e){ /* keep the last-known config on transient errors */ }
}

function renderBoard(){
  const ab = $("#boardAgents");
  const active = s => s.state === "running" || s.state === "waiting_approval";
  const shown = S.rosterFilter === "active" ? S.sessions.filter(active) : S.sessions;
  if (!shown.length){
    ab.innerHTML = `<div class="empty">${esc(t(S.rosterFilter === "active" && S.sessions.length ? "没有活跃会话" : "暂无数据"))}</div>`;
  } else {
    ab.innerHTML = shown.map(s => `
      <div class="row">
        <div class="grow">
          <div class="t1">${esc(label(s.kind))} <span style="color:var(--faint);font-size:11px">${esc(s.instance||"")}</span></div>
          <div class="t2">${esc(s.id)}${s.cwd ? "  ·  " + esc(s.cwd) : ""}</div>
        </div>
        ${pillFor(s.state)}
      </div>`).join("");
  }

  const pb = $("#boardPending");
  const pend = [...S.pending.values()];
  pb.innerHTML = pend.length ? pend.map(r => `
    <div class="row">
      <div class="grow">
        <div class="t1">${esc(label(kindOf(r.agent, r.session_id)))} · ${esc(r.tool||"")}</div>
        <div class="t2">${esc(r.command || "")}</div>
      </div>
      <span class="risk ${r.risk||"low"}">${esc(r.risk||"low")}</span>
      ${pillFor("waiting_approval")}
    </div>`).join("") : `<div class="empty">${esc(t("暂无数据"))}</div>`;

  const rb = $("#boardRecent");
  const recent = S.events.slice(-12).reverse();
  rb.innerHTML = recent.length ? recent.map(evHTML).join("") : `<div class="empty">${esc(t("暂无数据"))}</div>`;
}

function eventTextParts(e){
  const p = e.payload || {};
  switch(e.type){
    case "permission_request": return [`${label(kindOf(e.agent, e.session_id))} · ${p.tool||""}`, p.command || p.request_id || ""];
    case "permission_resolved": return [`${p.outcome||""} · ${p.decided_by||""}`, p.rule_scope && p.rule_scope !== "none" ? "rule_scope=" + p.rule_scope : (p.decision || "")];
    case "status": return [`${label(kindOf(e.agent, e.session_id))} → ${p.state||""}`, e.session_id || ""];
    case "tool_call": return [`${p.tool||""}${p.action ? " · " + p.action : ""}`, p.command || p.call_id || ""];
    case "tool_result": return [`${p.tool||""} · result`, p.call_id || ""];
    case "task": return [`${p.action||"task"} · ${p.method||""}`, p.request_id || ""];
    case "error": return [p.message ? String(p.message).slice(0,140) : "error", ""];
    default: return [e.type, p.request_id || ""];
  }
}

function evHTML(e){
  const [txt, detail] = eventTextParts(e);
  return `<div class="ev">
    <span class="ev-time">${esc(fmtTime(e.ts))}</span>
    <span class="ev-kind">${esc(e.type)}</span>
    <span class="ev-body"><span class="ev-text">${esc(txt)}</span><span class="ev-detail">${esc(detail)}</span></span>
  </div>`;
}

// effectiveState applies the 假活 detection (PRD F4): a session that claims
// to be running but had no activity for >120s is displayed as 疑似失联 —
// the Hub never kills processes on its own (spec §3.3).
const STALE_MS = 120000;
function effectiveState(s){
  if ((s.state === "running" || s.state === "waiting_approval") && s.last && (Date.now() - s.last) > STALE_MS) return "dead";
  return s.state;
}
function sessionPill(s){
  const st = effectiveState(s);
  if (st === "dead"){
    return `<span class="pill s-dead"><span class="dot"></span>⚠ ${esc(t("疑似失联"))}</span>`;
  }
  return pillFor(st);
}
function renderSessions(){
  const b = $("#sessionBody");
  if (!S.sessions.length){ b.innerHTML = `<div class="empty">${esc(t("暂无数据"))}</div>`; b.__lastHtml = ""; return; }
  const html = S.sessions.map(s => {
    // P1-6: buttons follow the SERVER's capabilities (GET /api/sessions →
    // capabilities:{continue,fork,terminal,reason}); fork copies render none
    // of the three actions and the reason sits on hover. Local dead/managed
    // refinements still narrow what the server allows.
    const caps = s.caps || {};
    const capTermKind = s.kind === "claude_code" || s.kind === "codex";
    // C-4: managed sessions WITH a captured agent session id are resumable
    // (native resume targets agentSessionId); only legacy rows (no id) stay hint-only.
    const managedTask = String(s.id||"").startsWith("task-") && !s.agentSessionId;
    // A stale (疑似失联) session has no live agent to resume; managed sessions
    // without an agent session id have nothing native to resume either.
    const dead = effectiveState(s) === "dead";
    const canContinue = caps.continue !== false && !dead && !managedTask;
    const canFork = caps.fork !== false && !dead;
    const canTerm = caps.terminal !== false && capTermKind && !managedTask && !dead;
    const why = caps.reason || t("该操作当前不可用");
    const open = S.openSession === s.id;
    return `
    <div class="row" data-action="toggleSession" data-id="${esc(s.id)}" style="cursor:pointer">
      <div class="grow">
        <div class="t1" title="${esc(s.id)}">${esc(shortId(s.id))}${s.title ? " · " + esc(s.title) : ""}</div>
        <div class="t2">${esc(label(s.kind))} · ${esc(s.cwd||"")} · ${t("会话")}${" "}${s.turns != null ? s.turns : "—"}</div>
      </div>
      ${sessionPill(s)}
      <button class="btn" data-action="sessionContinue" data-id="${esc(s.id)}" ${canContinue ? "" : "disabled"} title="${esc(canContinue ? t("继续此会话") : why)}">${esc(t("继续此会话"))}</button>
      <button class="btn" data-action="sessionFork" data-id="${esc(s.id)}" ${canFork ? "" : "disabled"} title="${esc(canFork ? t("以当前会话为父创建新会话（默认不 fork，此为显式操作）") : why)}">${esc(t("分叉继续"))}</button>
      ${canTerm ? `<button class="btn" data-action="sessionTerminal" data-id="${esc(s.id)}">${esc(t("打开内嵌终端"))}</button>`
        : (capTermKind && !dead ? `<span class="t2" title="${esc(why)}">${esc(t("内嵌终端不可用"))}</span>` : "")}
    </div>
    ${open ? sessionDetailHTML(s) : ""}`;
  }).join("");
  // P2-9 ②: only replace DOM when the markup actually changed — an expanded
  // session with tool-call fetches in flight must not collapse or lose focus.
  if (b.__lastHtml !== html){
    const active = document.activeElement;
    const activeId = (active && b.contains(active) && active.dataset && active.dataset.id) || "";
    const scroll = b.scrollTop;
    b.innerHTML = html;
    b.__lastHtml = html;
    b.scrollTop = scroll;
    if (activeId){
      const el = b.querySelector(`[data-id="${CSS.escape(activeId)}"]`);
      if (el){ try { el.focus({preventScroll:true}); } catch(e){} }
    }
  }
}

// mdRender renders a conservative Markdown subset for agent utterances
// (user request 2026-11-14: 回话支持 Markdown). Escape-first — no raw HTML
// ever passes through — then fences, headings, lists, inline code, bold,
// italic, and http(s)-only links. Offline console: hand-rolled, no CDN.
function mdRender(src){
  const escAll = t => String(t).replace(/&/g,"&amp;").replace(/</g,"&lt;").replace(/>/g,"&gt;").replace(/"/g,"&quot;");
  const inline = t => {
    t = escAll(t);
    t = t.replace(/`([^`\n]+)`/g, '<code class="mdcode">$1</code>');
    t = t.replace(/\*\*([^*\n]+)\*\*/g, "<b>$1</b>");
    t = t.replace(/(^|[^*\w])\*([^*\n]+)\*/g, "$1<i>$2</i>");
    t = t.replace(/\[([^\]]+)\]\((https?:\/\/[^)\s]+)\)/g, '<a href="$2" target="_blank" rel="noopener noreferrer" class="mdlink">$1</a>');
    return t;
  };
  const out = [];
  let inCode = false, codeBuf = [];
  for (const ln of String(src||"").split("\n")){
    if (/^```/.test(ln.trim())){
      if (inCode){ out.push('<pre class="mdpre"><code>' + codeBuf.join("\n") + "</code></pre>"); codeBuf = []; inCode = false; }
      else inCode = true;
      continue;
    }
    if (inCode){ codeBuf.push(escAll(ln)); continue; }
    const h = ln.match(/^(#{1,4})\s+(.*)/);
    if (h){ out.push('<div class="mdhead">' + inline(h[2]) + "</div>"); continue; }
    const li = ln.match(/^\s*[-*]\s+(.*)/);
    if (li){ out.push('<div class="mdli">• ' + inline(li[1]) + "</div>"); continue; }
    out.push(inline(ln));
  }
  if (inCode && codeBuf.length) out.push('<pre class="mdpre"><code>' + codeBuf.join("\n") + "</code></pre>");
  return out.join("\n");
}

// talkBubbles renders the agent's actual utterances (回话内容, user request
// 2026-11-14): consecutive status events carrying content/plan are merged
// into one bubble per turn so streamed chunks read as a single answer.
function talkBubbles(sessionId){
  const evs = (S.eventsBySession[sessionId] || S.events.filter(e => e.session_id === sessionId))
    .filter(e => e.type === "status" && e.payload && (e.payload.content || e.payload.plan));
  if (!evs.length) return "";
  const turns = [];
  for (const e of evs){
    const prev = turns[turns.length - 1];
    const gap = prev ? (e._ts || 0) - prev.lastTs : Infinity;
    if (prev && prev.kind === (e.payload.plan ? "plan" : "text") && gap < 5000){
      // Same turn: append the streamed chunk.
      if (e.payload.content) prev.text += (prev.text ? "\n" : "") + e.payload.content;
      if (e.payload.plan) prev.text += (prev.text ? "\n" : "") + e.payload.plan;
      prev.lastTs = e._ts || prev.lastTs;
    } else {
      turns.push({ kind: e.payload.plan ? "plan" : "text",
                   text: e.payload.content || e.payload.plan || "",
                   ts: e.ts, lastTs: e._ts || 0 });
    }
  }
  return `
    <div style="padding:4px 16px 10px">
      <div class="strip-meta" style="margin-bottom:6px">${t("Agent 回话")}</div>
      ${turns.map(tn => `
        <div style="background:var(--surface3,rgba(255,255,255,.04));border:1px solid var(--line);border-radius:8px;padding:8px 10px;margin:4px 0">
          <div style="font-size:10.5px;color:var(--faint);margin-bottom:4px">${esc(tn.kind === "plan" ? "plan" : "")}${esc(fmtTime(tn.ts))}</div>
          <div style="word-break:break-word;font-size:12.5px;line-height:1.5;color:var(--fg)" class="mdbody">${mdRender(tn.text)}</div>
        </div>`).join("")}
    </div>`;
}

// sessionDetailHTML is the Hub 内只读 session 视图 (PRD F8): header + task
// prompt + agent talk bubbles + tool-call trail + the session event tail.
function sessionDetailHTML(s){
  const evs = S.events.filter(e => e.session_id === s.id).slice(-50).reverse();
  const calls = (S.toolCallsBySession[s.id] || []);
  // P1-5: each trail row expands to the full formatted raw_input with a copy
  // button (details/summary — no re-render needed to toggle).
  const trail = calls.length ? `
    <div style="padding:0 16px 8px">
      ${calls.map((c, i) => `
        <details class="ev tool-ev">
          <summary title="${esc(c.rawInput||"")}">
          <span class="ev-time">${esc(fmtTime((c.createdAt||0)*1000))}</span>
          <span class="ev-kind">${esc(c.name||"tool")}</span>
          <span class="ev-body"><span class="ev-text">${esc(c.status||"")}${c.risk && c.risk !== "low" ? " · risk:" + esc(c.risk) : ""}</span>
          <span class="ev-detail">${esc(String(c.rawInput||"").slice(0,80))}</span></span>
          </summary>
          <div class="tool-input">
            <button class="btn" data-action="copyToolInput" data-call="${esc(String(i))}" data-id="${esc(s.id)}">${esc(t("复制入参"))}</button>
            <pre>${esc(formatToolInput(c.rawInput))}</pre>
          </div>
        </details>`).join("")}
    </div>` : "";
  // Full dispatch prompt for this session (user request: 看到回话的具体内容 —
  // the prompt is the user's half of the conversation).
  const task = S.tasks.find(x => x.sessionId === s.id);
  const promptBlock = task && task.prompt ? `
    <div style="padding:4px 16px 6px">
      <div class="strip-meta" style="margin-bottom:4px">${t("任务描述")}</div>
      <div style="white-space:pre-wrap;word-break:break-word;font-size:12px;color:var(--muted);background:var(--surface);border:1px dashed var(--line);border-radius:8px;padding:8px 10px;max-height:140px;overflow:auto">${esc(task.prompt)}</div>
    </div>` : "";
  // P1-5: session event pagination strip — 已加载 X（/ 共 Y，缺失则省略）.
  const loaded = (S.eventsBySession[s.id] || []).length;
  const done = !!S.sessionEventsDone[s.id];
  const paging = `
    <div style="padding:2px 16px 6px;display:flex;gap:10px;align-items:center">
      <span class="strip-meta">${t("已加载 N 条").replace("N", loaded)}</span>
      <button class="btn" data-action="loadEarlier" data-id="${esc(s.id)}"${done || !S.sessionCursor[s.id] ? " disabled" : ""}>${done ? esc(t("已到会话起点")) : esc(t("加载更早"))}</button>
    </div>`;
  return `
  <div style="background:var(--surface2);border-bottom:1px solid var(--line)">
    <div style="padding:10px 16px;display:flex;gap:8px;flex-wrap:wrap;align-items:center">
      <div class="strip-meta" style="margin-right:auto">${t("会话详情")} · ${esc(label(s.kind))} · ${esc(s.cwd||"")} · origin=${esc(s.origin||"—")}${s.parent ? " · fork←" + esc(s.parent) : ""} · tokens ${s.tokensIn||0}/${s.tokensOut||0}</div>
      <button class="btn" data-action="exportSession" data-id="${esc(s.id)}" data-format="json" title="${esc(t("导出 JSON"))}">JSON</button>
      <button class="btn" data-action="exportSession" data-id="${esc(s.id)}" data-format="md" title="${esc(t("导出 Markdown"))}">MD</button>
    </div>
    ${promptBlock}
    ${talkBubbles(s.id)}
    ${paging}
    ${trail}
    ${evs.length ? evs.map(evHTML).join("") : `<div class="empty">${esc(t("暂无数据"))}</div>`}
  </div>`;
}

// formatToolInput pretty-prints a tool call's raw_input for the expanded trail
// row; non-JSON input is shown verbatim (P1-5 acceptance: 完整入参可读可复制).
function formatToolInput(raw){
  const s = String(raw || "");
  try {
    const v = JSON.parse(s);
    return typeof v === "string" ? s : JSON.stringify(v, null, 2);
  } catch(e){ return s; }
}

// refreshSessions re-pulls the session ledger (fork/continue flows).
async function fetchToolCalls(sessionId){
  try {
    const j = await api("/api/tool-calls?sessionId=" + encodeURIComponent(sessionId) + "&limit=50");
    S.toolCallsBySession[sessionId] = j.toolCalls || j.calls || [];
  } catch(e){ /* trail is best-effort */ }
}

// fetchSessionEvents pulls this session's persisted event stream (vibe-trial
// R2-F5 made status events carry the agent's utterances; the detail view now
// renders them as 回话 bubbles — user request 2026-11-14: 看到回话的具体内容).
// The API returns oldest-first. P1-5: first page is capped at 200; older
// history arrives through 加载更早 cursor pagination (next_cursor from
// /api/events), so a long session does not stall the detail view.
async function fetchSessionEvents(sessionId){
  try {
    const j = await api("/api/events?session=" + encodeURIComponent(sessionId) + "&limit=200");
    S.eventsBySession[sessionId] = j.events || [];
    S.sessionCursor[sessionId] = j.next_cursor || null;
    // A short first page means the whole session is already here.
    S.sessionEventsDone[sessionId] = !j.next_cursor;
  } catch(e){ /* fallback to in-memory ring below */ }
}

// loadEarlierSessionEvents appends the next older page in front of the
// loaded window (P1-5 acceptance: cursor pagination + 到起点终态).
async function loadEarlierSessionEvents(sessionId){
  const cursor = S.sessionCursor[sessionId];
  if (!cursor || S.sessionEventsDone[sessionId]) return;
  try {
    const j = await api("/api/events?session=" + encodeURIComponent(sessionId)
      + "&limit=200&before=" + encodeURIComponent(cursor));
    const older = j.events || [];
    S.eventsBySession[sessionId] = older.concat(S.eventsBySession[sessionId] || []);
    if (j.next_cursor) S.sessionCursor[sessionId] = j.next_cursor;
    else { S.sessionCursor[sessionId] = null; S.sessionEventsDone[sessionId] = true; }
    renderSessions();
  } catch(e){ toast(friendlyError(e)); }
}

async function refreshSessions(){
  try {
    const se = await api("/api/sessions");
    S.sessions = (se.sessions || []).map(s => ({
      id: s.id, kind: s.agentKind || "claude_code", version: "", instance: INSTANCE,
      cwd: s.cwd, turns: s.turns, state: mapState(s.status),
      rawStatus: s.status,
      title: s.title || "", origin: s.origin || "managed", parent: s.parentSessionId || "",
      tokensIn: s.inputTokens || 0, tokensOut: s.outputTokens || 0,
      answer: s.answer || "", agentSessionId: s.agentSessionId || "",
      caps: s.capabilities || null, // P1-6 server-side action capabilities
      last: (s.updatedAt || 0) * 1000, created: (s.createdAt || 0) * 1000
    }));
    renderAll();
  } catch(e){ toast(friendlyError(e)); }
}

function filteredEvents(){
  return S.events.filter(e => {
    if (S.eventFilterType !== "all" && e.type !== S.eventFilterType) return false;
    if (S.eventFilterSession !== "all" && e.session_id !== S.eventFilterSession) return false;
    return true;
  }).sort((a, b) => (a.ts || 0) - (b.ts || 0));
}

function renderTimeline(){
  const b = $("#timeline");
  const events = filteredEvents();
  if (!events.length){ b.innerHTML = `<div class="empty">${esc(t("暂无数据"))}</div>`; return; }
  // P0-2: render the whole loaded set (oldest first) — no slice(-300) window
  // hiding fetched history. content-visibility keeps large lists cheap.
  b.innerHTML = events.map(evHTML).join("");
  const cap = S.events.length >= 2000;
  const cnt = $("#eventLoadCount");
  if (cnt) cnt.textContent = t("已载入 N 条（上限 2000）").replace("N", S.events.length) + (cap ? " · " + t("事件缓冲已达上限，更早的实时事件被丢弃") : "");
}

function refreshEventSessionFilter(){
  const sel = $("#eventSessionFilter");
  if (!sel) return;
  const ids = new Set([...S.sessions.map(s => s.id), ...S.events.map(e => e.session_id).filter(Boolean)]);
  // P1-7: a programmatic filter (notification click → 事件流) must survive
  // the rebuild even before its <option> exists.
  const current = (S.eventFilterSession && S.eventFilterSession !== "all") ? S.eventFilterSession : (sel.value || "all");
  sel.innerHTML = `<option value="all" data-i18n="event.allSessions">${esc(t("全部会话"))}</option>` +
    [...ids].map(id => `<option value="${esc(id)}">${esc(id)}</option>`).join("");
  sel.value = ids.has(current) ? current : "all";
  S.eventFilterSession = sel.value;
  localize();
}

// The live ring only holds the daemon session; the durable audit lives in
// SQLite. Explicitly load history instead of implying "含历史" in an empty view.
async function loadEventHistory(reset){
  const btn = $("#btnTimelineHistory");
  if (!btn) return;
  if (reset) S.eventCursor = "";
  btn.disabled = true;
  try {
    const params = new URLSearchParams({limit: "200"});
    if (S.eventFilterType !== "all") params.set("type", S.eventFilterType);
    if (S.eventFilterSession !== "all") params.set("session", S.eventFilterSession);
    if (S.eventCursor) params.set("before", S.eventCursor);
    const j = await api("/api/events?" + params.toString());
    const seen = new Set(S.events.map(eventDedupeKey));
    for (const e of (j.events || [])){
      const k = eventDedupeKey(e);
      if (k && seen.has(k)) continue;
      S.events.push(e);
      if (k) { seen.add(k); S.seenEventKeys.add(k); }
    }
    S.events.sort((a, b) => (a.ts || 0) - (b.ts || 0));
    S.eventCursor = j.next_cursor || "";
    S.eventHasMore = !!S.eventCursor;
    // P0-2: terminal state — exhausted cursor disables the button instead of
    // silently re-fetching the newest page on the next click.
    btn.disabled = !S.eventHasMore;
    btn.dataset.i18n = S.eventHasMore ? "event.loadMore" : "event.allLoaded";
    btn.textContent = t(S.eventHasMore ? "加载更多" : "已全部加载");
    S.eventHistoryLoaded = true;
    renderTimeline(); renderCounts(); refreshEventSessionFilter();
    toast(t(reset ? "已加载历史事件" : "已加载更多事件"));
  } catch(e){ toast(friendlyError(e)); }
  finally { btn.disabled = !S.eventHasMore; }  // exhausted cursor stays disabled
}

function csvCell(v){
  const s = v === undefined || v === null ? "" : String(v);
  return /[",\n]/.test(s) ? '"' + s.replace(/"/g, '""') + '"' : s;
}

function exportEventsCSV(){
  try {
    const rows = [["event_id", "ts", "type", "session_id", "agent", "text", "detail"]];
    const n = filteredEvents().length;
    for (const e of filteredEvents()){
      const [txt, detail] = eventTextParts(e);
      rows.push([e.event_id || e.id || "", e.ts || "", e.type || "", e.session_id || "", e.agent?.kind || "", txt, detail]);
    }
    const csv = "\ufeff" + rows.map(r => r.map(csvCell).join(",")).join("\r\n");
    const url = URL.createObjectURL(new Blob([csv], {type: "text/csv;charset=utf-8"}));
    const a = document.createElement("a");
    const d = new Date();
    const stamp = d.getFullYear() + String(d.getMonth()+1).padStart(2,"0") + String(d.getDate()).padStart(2,"0") + "-" + String(d.getHours()).padStart(2,"0") + String(d.getMinutes()).padStart(2,"0");
    a.href = url; a.download = "events-" + stamp + "-n" + n + ".csv"; a.click();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
    // P0-2: the toast names the export scope so 界面口径与文件内容可对账.
    toast(t("已导出已加载 N 条").replace("N", n));
  } catch(e){ toast(t("导出失败")); }
}

// P0-2: clear the loaded set and refetch the newest page — the escape hatch
// for users lost deep in paged history.
async function resetEventTimeline(){
  S.events = [];
  S.eventCursor = "";
  S.eventHasMore = false;
  S.eventHistoryLoaded = false;
  renderTimeline(); renderCounts();
  await loadEventHistory(true);
  toast(t("已回到最新事件"));
}

function fmtAuditTime(ts){
  if (!ts) return "";
  const n = Number(ts);
  const d = new Date(n > 1e12 ? n : n * 1000);
  if (isNaN(d)) return "";
  return d.toLocaleTimeString("zh-CN",{hour12:false}) + " " + d.toLocaleDateString("zh-CN");
}
function renderRules(){
  const b = $("#ruleBody"), c = $("#ruleCount");
  if (c) c.textContent = String(S.rules.length);
  if (!S.rules.length){ b.innerHTML = `<div class="empty-inline">${esc(t("无匹配规则"))}</div>`; return; }
  b.innerHTML = S.rules.map(r => `
    <div class="rule-row">
      <div class="grow">
        <span class="rule-key">${esc(r.tool)}${r.arg_pattern && r.arg_pattern !== "*" ? "(" + esc(r.arg_pattern) + ")" : ""}</span>
        <span class="rule-meta">  ${esc(label(r.agent_kind))}  ·  ${esc(r.scope)}${r.session_id ? "  ·  " + esc(r.session_id) : ""}${r.created_at ? "  ·  " + esc(new Date(r.created_at).toLocaleString()) : ""}</span>
      </div>
      <div class="rule-actions">
        <button class="linkbtn" data-action="editRule" data-id="${esc(r.id)}">${esc(t("编辑"))}</button>
        <button class="linkbtn" data-action="delRule" data-id="${esc(r.id)}">${esc(t("删除"))}</button>
      </div>
    </div>`).join("");
}
function renderApprovalMemory(){
  const b = $("#memoryBody"), c = $("#memoryCount");
  if (c) c.textContent = String(S.memory.length);
  if (!S.memory.length){ b.innerHTML = `<div class="empty-inline">${esc(t("无匹配记忆"))}</div>`; return; }
  b.innerHTML = S.memory.map(m => `
    <div class="rule-row">
      <div class="grow">
        <span class="rule-key">${esc(m.decision === "deny" ? "✕ " : "✓ ")}${esc(label(m.agentKind))}/${esc(m.tool)}</span>
        <span class="rule-meta">  ${esc(m.commandPattern || "*")}  ·  ${esc(m.scope || "always")}  ·  ${esc(m.confirmCount)} 次确认${m.updatedAt ? "  ·  " + esc(fmtAuditTime(m.updatedAt)) : ""}</span>
      </div>
      <div class="rule-actions">
        <button class="linkbtn" data-action="editMemory" data-id="${esc(m.id)}">${esc(t("编辑"))}</button>
        <button class="linkbtn" data-action="delMemory" data-id="${esc(m.id)}">${esc(t("删除"))}</button>
      </div>
    </div>`).join("");
}
function renderApprovals(){
  const b = $("#approvalBody"), c = $("#approvalCount");
  if (c) c.textContent = String(S.approvals.length);
  if (!S.approvals.length){ b.innerHTML = `<div class="empty-inline">${esc(t("无审批记录"))}</div>`; return; }
  b.innerHTML = S.approvals.slice(0, 100).map(a => `
    <div class="rule-row">
      <div class="grow">
        <span class="rule-key">${esc(a.decision === "deny" ? "✕ " : "✓ ")}${esc(a.type || "user")}</span>
        <span class="rule-meta">  ${esc(a.sessionId || "")}  ·  ${esc(a.decisionBy || "")}  ·  ${esc(fmtAuditTime(a.decidedAt))}${a.notes ? "  ·  " + esc(a.notes) : ""}</span>
      </div>
    </div>`).join("");
}
function ruleQuery(){
  const q = $("#ruleSearch") ? $("#ruleSearch").value.trim() : "";
  const scope = $("#ruleScopeFilter") ? $("#ruleScopeFilter").value : "all";
  return "?q=" + encodeURIComponent(q) + (scope === "all" ? "" : "&scope=" + encodeURIComponent(scope));
}
async function refreshRules(){
  try {
    const j = await api("/api/rules" + ruleQuery());
    S.rules = j.rules || [];
    renderRules();
  } catch(e){ /* keep the last-known rules on transient errors */ }
}
async function refreshApprovalMemory(){
  try { const j = await api("/api/approval-memory" + ruleQuery()); S.memory = j.approvalMemory || []; renderApprovalMemory(); }
  catch(e){}
}
async function refreshApprovals(){
  try { const j = await api("/api/approvals?limit=100" + ruleQuery().replace("?", "&")); S.approvals = j.approvals || []; renderApprovals(); }
  catch(e){}
}
async function downloadApiFile(path, filename){
  try {
    const r = await fetch(BASE + path, {headers: {"Authorization": "Bearer " + TOKEN}});
    if (!r.ok) throw new Error(String(r.status));
    const blob = await r.blob();
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a"); a.href = url; a.download = filename; a.click();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
    toast(t("已导出"));
  } catch(e){ toast(t("导出失败")); }
}
function openEditor(kind, id){
  const isRule = kind === "rule";
  const item = isRule ? S.rules.find(r => r.id === id) : S.memory.find(m => String(m.id) === String(id));
  if (!item) return;
  const f = $("#editForm");
  f.dataset.kind = kind;
  $("#editId").value = id;
  $("#editAgent").value = isRule ? (item.agent_kind || "") : (item.agentKind || "");
  $("#editTool").value = item.tool || "";
  $("#editPattern").value = isRule ? (item.arg_pattern || "") : (item.commandPattern || "");
  $("#editScope").value = (isRule ? (item.scope || "").split(" · ").pop() : item.scope) === "session" ? "session" : "always";
  $("#editDecision").value = isRule ? "allow" : (item.decision || "allow");
  $("#editSession").value = isRule ? (item.session_id || "") : "";
  $("#editTitle").dataset.i18n = isRule ? "edit.rule" : "edit.memory";
  $("#editTitle").textContent = t($("#editTitle").dataset.i18n);
  $("#editModal").classList.remove("hidden");
}
function closeEditor(){ $("#editModal").classList.add("hidden"); }
async function saveEditor(ev){
  ev.preventDefault();
  const f = $("#editForm"), isRule = f.dataset.kind === "rule", id = $("#editId").value;
  const scope = $("#editScope").value;
  const body = isRule
    ? JSON.stringify({tool:$("#editTool").value.trim(), arg_pattern:$("#editPattern").value.trim() || "*", agent_kind:$("#editAgent").value.trim(), scope, session_id:$("#editSession").value.trim(), effect:"allow"})
    : JSON.stringify({agentKind:$("#editAgent").value.trim(), tool:$("#editTool").value.trim(), commandPattern:$("#editPattern").value.trim() || "*", decision:$("#editDecision").value, scope, confirmCount:(S.memory.find(m => String(m.id) === String(id)) || {}).confirmCount ?? 2});
  try {
    await api("/api/" + (isRule ? "rules/" + encodeURIComponent(id) : "approval-memory/" + encodeURIComponent(id)),
      {method:"PUT", body, idempotencyKey:"edit-" + f.dataset.kind + "-" + id + "-" + crypto.randomUUID()});
    closeEditor();
    toast(t("保存成功"));
    await refreshRules(); await refreshApprovalMemory(); await refreshApprovals();
    broadcastLocal(isRule ? "rules.changed" : "approval-memory.changed", {id});
  } catch(e){ toast(friendlyError(e)); }
}

/* ---------- notifications + continue ---------- */
function lsGet(k, d){
  try { const v = localStorage.getItem(k); return v == null ? d : v; } catch(e){ return d; }
}
function lsSet(k, v){ try { localStorage.setItem(k, v); } catch(e){} }

function renderNotify(){
  const gate = !!(window.isSecureContext && ("Notification" in window));
  let perm = "default";
  if (gate){ try { perm = Notification.permission; } catch(e){ perm = "denied"; } }
  const stateEl = $("#notifyState"), enableBtn = $("#btnNotifyEnable");
  if (stateEl) stateEl.textContent = !gate ? t("未支持")
    : perm === "granted" ? t("已开启")
    : perm === "denied" ? t("已拒绝") : t("未授权");
  if (enableBtn){
    // P1-7: with a partial push failure the button doubles as 重试.
    const pushAllOk = S.pushSteps && S.pushSteps.sw === "ok" && S.pushSteps.subscribe === "ok" && S.pushSteps.server === "ok";
    const pushPending = S.pushSupported && perm === "granted" && !pushAllOk;
    enableBtn.disabled = !gate || perm === "denied" || (perm === "granted" && !pushPending);
    enableBtn.textContent = pushPending ? t("重试推送注册") : t("启用通知");
    enableBtn.title = !gate ? t("未支持") : "";
  }
  const taskOn = lsGet("tarmac.notifyTask", "0") === "1";
  const taskBtn = $("#btnNotifyTask");
  if (taskBtn){
    taskBtn.textContent = taskOn ? t("开") : t("关");
    taskBtn.classList.toggle("on", taskOn);
    taskBtn.setAttribute("aria-pressed", taskOn ? "true" : "false");
  }
  const pushEl = $("#cfgNotifyPush");
  if (pushEl){
    // P1-7: the push row tells the truth per step. Never claim subscribed
    // unless SW + subscribe + server registration all succeeded.
    if (S.pushSupported === null) pushEl.textContent = t("未知");
    else if (!S.pushSupported) pushEl.textContent = t("未支持");
    else if (S.pushSteps && S.pushSteps.sw === "ok" && S.pushSteps.subscribe === "ok" && S.pushSteps.server === "ok")
      pushEl.textContent = t("已开启") + " · " + t("SW 已订阅");
    else if (S.pushSteps){
      const bp = S.pushSteps.sw !== "ok" ? t("SW 注册失败")
        : S.pushSteps.subscribe !== "ok" ? t("推送订阅失败")
        : t("服务端未登记订阅");
      pushEl.textContent = t("部分成功") + " · " + bp + " · " + t("重试");
    }
    else pushEl.textContent = t("未开启") + " · " + t("浏览器通知");
  }
  const fei = $("#cfgNotifyFeishu");
  if (fei){
    if (S.notifyFeishuConfigured === null) fei.textContent = t("未知");
    else if (S.notifyFeishuConfigured) fei.textContent = t("已配置") + " · " + t("尾号") + " " + (S.notifyFeishuTail || "—");
    else fei.textContent = t("未配置");
  }
  const wc = $("#cfgNotifyWecom");
  if (wc){
    if (S.notifyWecomConfigured === null) wc.textContent = t("未知");
    else if (S.notifyWecomConfigured) wc.textContent = t("已配置") + " · " + t("尾号") + " " + (S.notifyWecomTail || "—");
    else wc.textContent = t("未配置");
  }
  const tc = $("#cfgNotifyTaskCompletion");
  if (tc) tc.textContent = S.notifyTaskCompletion === null ? t("未知")
    : (S.notifyTaskCompletion ? t("已开启") : t("未配置"));
}

function urlB64ToUint8Array(base64String){
  const padding = "=".repeat((4 - base64String.length % 4) % 4);
  const base64 = (base64String + padding).replace(/-/g, "+").replace(/_/g, "/");
  const raw = atob(base64);
  const out = new Uint8Array(raw.length);
  for (let i = 0; i < raw.length; i++) out[i] = raw.charCodeAt(i);
  return out;
}

// Desktop Web Notification policy (live, non-replayed events only). Bodies
// carry only summaries — never command text or tool output.
function maybeNotify(e){
  try {
    if (!(window.isSecureContext && ("Notification" in window))) return;
    if (Notification.permission !== "granted") return;
    if (lsGet("tarmac.notifyDesktop", "0") !== "1") return;
    const p = e.payload || {};
    const type = e.type || "";
    const kind = kindOf(e.agent, e.session_id);
    const sid = String(e.session_id || "");
    const short = sid.slice(0, 8);
    const rid = p.request_id || p.call_id || "";
    let act = "", immediate = false, taskDone = false;
    if (type === "permission_request"){
      act = t("待放行"); immediate = true;
    } else if (type === "status"){
      const st = p.state || "";
      if (st === "failed" || st === "dead"){ act = t("会话失败"); immediate = true; }
      else if (st === "finished"){ act = t("任务完成"); taskDone = true; }
      else return;
    } else if (type === "error"){
      act = t("错误"); immediate = true;
    } else if (type === "task" && p.action === "finished"){
      act = t("任务完成"); taskDone = true;
    } else return;
    if (!immediate && !(taskDone && lsGet("tarmac.notifyTask", "0") === "1")) return;

    const bits = [];
    if (kind) bits.push(label(kind));
    if (type === "permission_request" && p.tool) bits.push(String(p.tool));
    else if (p.state) bits.push(String(p.state));
    else if (p.action) bits.push(String(p.action));
    if (p.risk) bits.push("risk:" + p.risk);
    if (short) bits.push(short);
    const n = new Notification("AgentTarmac · " + act, {
      body: bits.join(" · "),
      tag: "agenthub:" + type + ":" + sid + ":" + rid,
      renotify: true,
    });
    // P1-7 acceptance #3/#4: the click routes to the concrete target; when
    // the target is gone (handled/deleted) say so and land on the list.
    n.onclick = () => { try { window.focus(); } catch(err){} routeNotification(type, p, sid, rid); };
  } catch(err){ /* a broken notification API must never break event rendering */ }
}

// routeNotification implements PRD P1-7 acceptance #3/#4: a desktop
// notification click lands on the concrete target (approval card, task row,
// expanded session, filtered event stream) — never on a generic tab. When
// the target no longer exists (request already handled, task deleted) it
// says so in a toast and falls back to the list view.
function routeNotification(type, p, sid, rid){
  if (type === "permission_request"){
    setView("desk");
    if (S.pending && S.pending.has(rid)){
      S.selected = rid;
      renderApprovals();
    } else {
      toast(t("该放行请求已处理，可在事件流中查看结果"));
    }
    return;
  }
  if (type === "finished" || type === "task finished"){
    setView("tasks");
    S.taskFilter = "all";
    const tid = p && p.task_id;
    renderTasks();
    if (tid) flashRow('#taskBody .row[data-task-id="' + CSS.escape(tid) + '"]',
      () => toast(t("该任务已不在列表中")));
    return;
  }
  if (type === "failed" || type === "dead"){
    setView("sessions");
    openSessionDetail(sid, () => toast(t("该会话已不在列表中")));
    return;
  }
  // errors and anything else → the event stream filtered to this session.
  setView("events");
  if (sid){
    S.eventFilterSession = sid;
    refreshEventSessionFilter();
    loadEventHistory(true);
  }
}

// openSessionDetail expands a session row and flashes it (shared with the
// approval-bar openSession entry point).
function openSessionDetail(sid, missing){
  if (!S.sessions.some(s => s.id === sid)){
    refreshSessions().then(() => {
      if (!S.sessions.some(s => s.id === sid)){ if (missing) missing(); renderSessions(); return; }
      openSessionDetail(sid, missing);
    });
    return;
  }
  S.openSession = sid;
  fetchToolCalls(sid).then(renderSessions);
  fetchSessionEvents(sid).then(renderSessions);
  renderSessions();
  flashRow('#sessionBody .row[data-id="' + CSS.escape(sid) + '"]');
}

// flashRow scrolls a row into view and plays the existing .flash animation.
function flashRow(sel, missing){
  setTimeout(() => {
    const row = document.querySelector(sel);
    if (!row){ if (missing) missing(); return; }
    row.scrollIntoView({block:"center", behavior:"smooth"});
    row.classList.remove("flash");
    void row.offsetWidth;
    row.classList.add("flash");
    setTimeout(() => row.classList.remove("flash"), 1700);
  }, 90);
}

async function loadNotifyStatus(){
  try {
    const j = await api("/api/notify/status");
    S.notifyFeishuConfigured = !!j.feishu;
    S.notifyFeishuTail = typeof j.feishu_tail === "string" ? j.feishu_tail : "";
    S.notifyWecomConfigured = !!j.wecom;
    S.notifyWecomTail = typeof j.wecom_tail === "string" ? j.wecom_tail : "";
    S.notifyTaskCompletion = typeof j.task_completion === "boolean" ? j.task_completion : null;
    S.vapidPublicKey = typeof j.vapid_public_key === "string" ? j.vapid_public_key : "";
    S.pushSupported = !!j.push;
    const ret = $("#cfgRetention");
    if (ret) ret.textContent = j.retention_days > 0 ? j.retention_days + " " + "days" : "∞";
  } catch(e){
    S.notifyFeishuConfigured = null; // unknown — never break the first paint
    S.notifyFeishuTail = "";
    S.notifyWecomConfigured = null;
    S.notifyWecomTail = "";
    S.notifyTaskCompletion = null;
  }
  renderNotify();
}

let continueId = null;
function openContinue(id){
  continueId = id;
  $("#continueTarget").textContent = id;
  $("#continueText").value = "";
  $("#continueForm").classList.remove("hidden");
  try { $("#continueText").focus(); } catch(e){}
}
function closeContinue(){
  $("#continueForm").classList.add("hidden");
  continueId = null;
}
async function sendContinue(){
  if (!continueId) return;
  const text = $("#continueText").value.trim();
  if (!text){ toast(t("请输入新任务内容")); return; }
  const btn = $("#btnContinueSend");
  if (btn) btn.disabled = true;
  try {
    // PRD F7 "继续此会话": F6 task-* sessions re-dispatch a fresh task in the
    // same workspace; managed ACP sessions ride the Hub→agent command bus;
    // attached claude_code/codex resume via the vendor's native headless
    // command. The endpoint reports which path it took via "mode".
    const j = await api("/api/sessions/" + encodeURIComponent(continueId) + "/continue",
      {method:"POST", body: JSON.stringify({text})});
    // session-resume (C-4) continues the SAME session row; task-redispatch
    // forks a child. Both mint a task row — refresh the ledger for either.
    toast(j && j.mode === "task-redispatch" ? t("已重新派发任务")
        : j && j.mode === "session-resume" ? t("已续轮同一会话")
        : t("已提交，等待 Agent 响应"));
    closeContinue();
    refreshSessions();
    if (j && (j.mode === "task-redispatch" || j.mode === "session-resume")) refreshTasks();
  } catch(e){ toast(friendlyError(e)); }
  finally { if (btn) btn.disabled = false; }
}
async function testNotify(){
  const btn = $("#btnNotifyTest");
  if (btn) btn.disabled = true;
  const sel = $("#notifyTestChannel");
  const ch = sel ? String(sel.value || "") : "";
  try {
    const body = {text: "AgentTarmac 通知测试"};
    if (ch) body.channel = ch;
    await api("/api/notify/test", {method:"POST", body: JSON.stringify(body)});
    toast(t("通知测试已发送") + (ch ? " · " + t(ch === "feishu" ? "飞书" : "企业微信") : ""));
  } catch(e){ toast(friendlyError(e)); }
  finally { if (btn) btn.disabled = false; }
}

/* ---------- actions ---------- */
// decide maps the four clearance options onto this daemon's decision
// vocabulary; allowAlways enforces decision B's double confirmation by
// arming the button on the first click.
async function decide(id, choice, note){
  const decMap = {allow:"allow_once", allowSession:"allow_session", allowAlways:"allow_always", deny:"reject_once"};
  const body = {decision: decMap[choice] || choice, note: note || ""};
  if (choice === "allowAlways" && S.confirmArm.has(id)) body.confirm = true;
  let res;
  try {
    // Idempotency-Key: a retry or double-click replays the captured verdict
    // instead of erroring; the daemon dedupes on (method,path,key) for 24h.
    res = await api("/api/permission-requests/" + encodeURIComponent(id) + "/decision",
      {method:"POST", body: JSON.stringify(body), idempotencyKey: "decision-" + id + "-" + choice + "-" + (body.confirm ? "confirm" : "first")});
  } catch(e){
    // Another tab may have decided the same request first. The daemon returns
    // 409 with the persisted verdict; treat it as success so the console
    // converges instead of showing a conflict error.
    if (e.status === 409 && e.body && e.body.alreadyResolved){
      res = e.body;
    toast(t("该请求已在其他窗口处理过，已同步最新结果"));
    } else { toast(friendlyError(e)); return; }
  }
  if (res && res.requiresConfirmation){
    S.confirmArm.add(id);
  toast(t("永久放行需二次确认：请再点一次「永久放行」"));
    renderQueue();
    return;
  }
  S.pending.delete(id);
  S.confirmArm.delete(id);
  if (S.selected === id) S.selected = [...S.pending.keys()][0] || null;
  renderAll();
  // Cross-tab convergence: other tabs drop the request from their queue and
  // reload rules/memory immediately instead of waiting for their own WS ping.
  broadcastLocal("permission.resolved", {requestId: id, decision: body.decision});
  // Session/always verdicts become rules — keep the 规则 view honest
  // without waiting for the next full reload (决策闭环 §3.2).
  if (choice === "allowAlways" || choice === "allowSession" || (res && (res.decision === "allow_session" || res.decision === "allow_always"))){
    try { S.rules = (await api("/api/rules")).rules || []; renderRules(); } catch(e){}
  }
}
function openDeny(id){
  S.denyFor = id;
  const r = S.pending.get(id);
  $("#denyCmd").textContent = (r && r.command) || "";
  $("#denyNote").value = "";
  $("#denyModal").classList.remove("hidden");
  $("#denyNote").focus();
}
function closeDeny(){ $("#denyModal").classList.add("hidden"); S.denyFor = null; }

// P2-9 ①: the current view (and, where it matters, the selected object)
// lives in location.hash so F5 restores the operator's context.
function updateHash(){
  let h = "#" + (S.view || "board");
  if (S.view === "desk" && S.selected) h += "/" + S.selected;
  if (S.view === "sessions" && S.openSession) h += "/" + S.openSession;
  try { history.replaceState(null, "", h); } catch(e){}
}
function setView(v){
  S.view = v;
  $$(".view").forEach(el => el.classList.add("hidden"));
  const el = $("#view-" + v);
  if (el) el.classList.remove("hidden");
  $$(".navbtn[data-view]").forEach(b => b.classList.toggle("on", b.dataset.view === v));
  if (v === "tasks") refreshTasks();
  if (v === "sessions") refreshSessions();
  if (v === "settings") refreshAgentConfigs();
  if (v === "rules") { refreshRules(); refreshApprovalMemory(); refreshApprovals(); }
  updateHash();
}
window.__agenthubOpenClarification = function(requestId){
  const id = String(requestId || "");
  if (!id) return;
  setView("desk");
  if (S.clarifications.has(id)) S.selectedClarification = id;
  else if (S.pending.has(id)) S.selected = id;
  renderQueue();
  flashRow('#queue [data-clarification-id="' + CSS.escape(id) + '"], #queue [data-id="' + CSS.escape(id) + '"]', () => toast(t("该澄清请求已不在列表中")));
};
window.__agenthubOpenSession = function(sessionId){
  const id = String(sessionId || "");
  if (!id) return;
  setView("sessions");
  openSessionDetail(id, () => toast(t("该会话已不在列表中")));
};
// restoreFromHash runs once after initialLoad (P2-9 acceptance #1).
function restoreFromHash(){
  // location.hash is already clobbered by render-time updateHash() calls by
  // the time we get here — restore from the value captured at boot instead.
  const h = decodeURIComponent(BOOT_HASH || "").replace(/^#/, "");
  if (!h) return;
  const slash = h.indexOf("/");
  const v = slash < 0 ? h : h.slice(0, slash);
  const id = slash < 0 ? "" : h.slice(slash + 1);
  if (v === "sessions" && id){
    S.openSession = id;
    fetchToolCalls(id).then(renderSessions);
    fetchSessionEvents(id).then(renderSessions);
    setView("sessions");
    return;
  }
  if (v === "desk" && id){
    setView("desk");
    if (S.clarifications.has(id)){
      S.selectedClarification = id;
      renderQueue();
    } else if (S.pending && S.pending.has(id)){ S.selected = id; renderQueue(); }
    return;
  }
  if ($("#view-" + v)) setView(v);
}
function toast(msg){
  const wrap = $("#toasts");
  const el = document.createElement("div");
  el.className = "toast"; el.textContent = msg;
  wrap.appendChild(el);
  const all = wrap.querySelectorAll(".toast");
  if (all.length > 3) all[0].remove();
  setTimeout(() => { el.remove(); }, 4200);
}

// undoToast (P1-8 acceptance #2): a toast with a one-shot 撤销 button.
// The action runs once; the toast self-removes after the window elapses.
function undoToast(msg, actionLabel, action){
  const wrap = $("#toasts");
  const el = document.createElement("div");
  el.className = "toast";
  const span = document.createElement("span");
  span.textContent = msg + " ";
  const btn = document.createElement("button");
  btn.className = "linkbtn";
  btn.textContent = actionLabel;
  btn.addEventListener("click", () => { action(); btn.disabled = true; });
  el.appendChild(span); el.appendChild(btn);
  wrap.appendChild(el);
  const all = wrap.querySelectorAll(".toast");
  if (all.length > 3) all[0].remove();
  setTimeout(() => { el.remove(); }, 8000);
}

// restoreRule (P1-8): POST the captured rule view back to
// handleRestoreRule. The server accepts the display-label scope form too.
function restoreRule(rule){
  if (!rule || !rule.id){ toast(t("撤销失败：缺少规则数据")); return; }
  api("/api/rules", {method:"POST", body: JSON.stringify(rule),
    idempotencyKey: "rule-restore-" + rule.id + "-" + crypto.randomUUID()})
    .then(() => { refreshRules(); broadcastLocal("rules.changed", {id: rule.id}); toast(t("已撤销删除")); })
    .catch(err => toast(friendlyError(err)));
}

/* ---------- events ---------- */
$("#rail").addEventListener("click", e => {
  const b = e.target.closest("[data-view]");
  if (b) setView(b.dataset.view);
});
$("#langBtn").addEventListener("click", () => {
  const i = LANGS.indexOf(lang);
  setLang(LANGS[(i+1)%LANGS.length]);
});
$$("[data-lang-set]").forEach(b => b.addEventListener("click", () => setLang(b.dataset.langSet)));

/* #20 compact density: persisted; the html attribute drives all CSS overrides. */
const DENSITY_LSK = "tarmac.density";
function applyDensity(mode){
  const compact = mode === "compact";
  document.documentElement.dataset.density = compact ? "compact" : "comfortable";
  const b = $("#densityBtn");
  if (b){
    b.setAttribute("aria-pressed", String(compact));
    b.textContent = compact ? "⇕" : "⇵";
    b.title = compact ? t("舒适布局") : t("紧凑布局");
  }
  try { localStorage.setItem(DENSITY_LSK, compact ? "compact" : "comfortable"); } catch(e){}
}
let density = "comfortable";
try { if (localStorage.getItem(DENSITY_LSK) === "compact") density = "compact"; } catch(e){}
applyDensity(density);
$("#densityBtn").addEventListener("click", () => {
  applyDensity(document.documentElement.dataset.density === "compact" ? "comfortable" : "compact");
});

$("#queue").addEventListener("click", e => {
  const d = e.target.closest("[data-dec]");
  if (d){
    const choice = d.dataset.dec;
    if (choice === "deny") openDeny(d.dataset.id);
    else decide(d.dataset.id, choice);
    return;
  }
  const s = e.target.closest(".strip");
  if (s && s.dataset.clarificationId){
    S.selectedClarification = s.dataset.clarificationId;
    renderQueue();
    return;
  }
  if (s){ S.selected = s.dataset.id; renderQueue(); }
});
$("#queue").addEventListener("keydown", e => {
  if (e.key === "Enter" && e.target.classList.contains("strip")){
    if (e.target.dataset.clarificationId) S.selectedClarification = e.target.dataset.clarificationId;
    else S.selected = e.target.dataset.id;
    renderQueue();
  }
});
$("#denyModal").addEventListener("click", e => {
  const a = e.target.closest("[data-action]")?.dataset.action;
  if (!a) return;
  if (a === "denyCancel") closeDeny();
  if (a === "denyConfirm"){
    const id = S.denyFor;
    const note = $("#denyNote").value.trim();
    closeDeny();
    if (id) decide(id, "deny", note);
  }
});
document.addEventListener("click", e => {
  const rb = e.target.closest("[data-roster]");
  if (rb){
    S.rosterFilter = rb.dataset.roster;
    updateRosterSeg();
    renderBoard();
  }
  const a = e.target.closest("[data-action]")?.dataset.action;
  if (a === "submitClarification"){
    const el = e.target.closest("[data-action='submitClarification']");
    if (el && !el.disabled) submitClarification(el.dataset.id);
    return;
  }
  if (a === "toggleAgentConfig"){
    const el = e.target.closest("[data-action='toggleAgentConfig']");
    if (el && !el.disabled) toggleAgentConfig(el.dataset.kind, el.getAttribute("aria-pressed") !== "true");
    return;
  }
  if (a === "delAgentConfig"){
    const el = e.target.closest("[data-action='delAgentConfig']");
    if (el && !el.disabled) deleteAgentConfig(el.dataset.kind);
    return;
  }
  if (a === "rosterPrefill"){
    const el = e.target.closest("[data-action='rosterPrefill']");
    if (el && !el.disabled) prefillAgentConfig(Number(el.dataset.idx));
    return;
  }
  if (a === "delRule"){
    const el = e.target.closest("[data-action]");
    const id = el.dataset.id;
    // P1-8 acceptance #1: destructive actions confirm with the target named.
    const rule = S.rules.find(x => x.id === id);
    const name = rule ? (rule.tool + (rule.arg_pattern ? " " + rule.arg_pattern : "") + " · " + rule.scope) : id;
    if (!window.confirm(t("确认删除规则") + "：" + name + "？")) return;
    el.disabled = true;
    api("/api/rules/" + encodeURIComponent(id),
      {method:"DELETE", idempotencyKey: "rule-del-" + id})
      .then(() => {
        refreshRules(); broadcastLocal("rules.changed", {id});
        // P1-8 acceptance #2: undo window — the captured view goes back via
        // POST /api/rules (handleRestoreRule).
        undoToast(t("规则已删除"), t("撤销"), () => restoreRule(rule || {id}));
      })
      .catch(err => toast(friendlyError(err)))
      .finally(() => { el.disabled = false; });
  }
  if (a === "editRule"){
    openEditor("rule", e.target.closest("[data-action]").dataset.id);
  }
  if (a === "editMemory"){
    openEditor("memory", e.target.closest("[data-action]").dataset.id);
  }
  if (a === "delMemory"){
    const el = e.target.closest("[data-action]");
    const id = el.dataset.id;
    // P1-8 acceptance #1: confirm with the target named.
    const mem = (S.memory || []).find(x => String(x.id) === String(id));
    const name = mem ? (mem.agentKind + " · " + mem.tool + (mem.commandPattern ? " " + mem.commandPattern : "")) : id;
    if (!window.confirm(t("确认删除审批记忆") + "：" + name + "？")) return;
    el.disabled = true;
    api("/api/approval-memory/" + encodeURIComponent(id),
      {method:"DELETE", idempotencyKey: "memory-del-" + id})
      .then(() => { refreshApprovalMemory(); broadcastLocal("approval-memory.changed", {id}); toast(t("审批记忆已删除")); })
      .catch(err => toast(friendlyError(err)))
      .finally(() => { el.disabled = false; });
  }
  if (a === "sessionContinue"){
    const el = e.target.closest('[data-action="sessionContinue"]');
    if (el && !el.disabled) openContinue(el.dataset.id);
  }
  if (a === "toggleSession"){
    const id = e.target.closest("[data-action]").dataset.id;
    S.openSession = S.openSession === id ? null : id;
    if (S.openSession){
      fetchToolCalls(id).then(renderSessions);        // R4-F3 trail
      fetchSessionEvents(id).then(renderSessions);    // 回话 bubbles (2026-11-14)
    }
    renderSessions();
    updateHash();
  }
  if (a === "openSession"){
    // 放行条 → 会话视图跳转入口 (PRD F8: 三处入口之一)
    const sid = e.target.closest("[data-action]").dataset.id;
    setView("sessions");
    openSessionDetail(sid);
  }
  if (a === "copyId"){
    const el = e.target.closest('[data-action="copyId"]');
    if (!el) return;
    copyText(el.dataset.id || "").then(ok => toast(t(ok ? "ID 已复制" : "复制失败，请手动选择")));
  }
  if (a === "exportSession"){
    const el = e.target.closest("[data-action]");
    if (el && !el.disabled) downloadExport(el.dataset.id, el.dataset.format);
  }
  if (a === "loadEarlier"){
    const el = e.target.closest('[data-action="loadEarlier"]');
    if (el && !el.disabled) loadEarlierSessionEvents(el.dataset.id);
  }
  if (a === "copyToolInput"){
    const el = e.target.closest('[data-action="copyToolInput"]');
    if (!el) return;
    const call = (S.toolCallsBySession[el.dataset.id] || [])[Number(el.dataset.call)] || {};
    copyText(formatToolInput(call.rawInput)).then(ok => toast(t(ok ? "入参已复制" : "复制失败，请手动选择")));
  }
  if (a === "sessionFork"){
    const el = e.target.closest('[data-action="sessionFork"]');
    if (!el || el.disabled) return;
    el.disabled = true; // P1-8 acceptance #4
    api("/api/sessions/" + encodeURIComponent(el.dataset.id) + "/fork", {method:"POST",
      idempotencyKey: "session-fork-" + el.dataset.id + "-" + crypto.randomUUID()})
      .then(() => { toast(t("已创建分叉会话")); refreshSessions(); })
      .catch(err => toast(friendlyError(err)))
      .finally(() => { el.disabled = false; });
  }
  if (a === "sessionTerminal"){
    const el = e.target.closest('[data-action="sessionTerminal"]');
    if (!el) return;
    openTerminal(el.dataset.id);
  }
});

$("#btnNotifyEnable").addEventListener("click", () => {
  const gate = !!(window.isSecureContext && ("Notification" in window));
  if (!gate){ lsSet("tarmac.notifyDesktop", "0"); renderNotify(); return; }
  const apply = async perm => {
    if (perm === "granted"){
      lsSet("tarmac.notifyDesktop", "1");
      await enableDesktopPush(); // P1-7: three steps, each result recorded
    }
    else { lsSet("tarmac.notifyDesktop", "0"); toast(t("桌面通知未获授权")); }
    renderNotify();
  };
  let ret;
  try {
    if (Notification.requestPermission.length > 0){
      Notification.requestPermission(p => apply(p));
      return;
    }
    ret = Notification.requestPermission();
  } catch(err){ apply("denied"); return; }
  if (ret && typeof ret.then === "function") ret.then(p => apply(p)).catch(() => apply("denied"));
  else apply(ret || "denied");
});

// enableDesktopPush runs the three-step background-push chain and records
// every step's result (P1-7 acceptance #1): SW register → pushManager
// subscribe → server registration. All three must succeed for the settings
// row to claim 已开启 · SW 已订阅; a partial failure names the exact
// breakpoint and leaves 重试 to the same button.
async function enableDesktopPush(){
  S.pushSteps = { sw: "pending", subscribe: "pending", server: "pending" };
  if (!(S.pushSupported && S.vapidPublicKey && "serviceWorker" in navigator)){
    S.pushSteps = { sw: "fail", subscribe: "fail", server: "fail" };
    toast(t("后台推送不可用（缺少 VAPID 公钥或 SW 支持）"));
    renderNotify();
    return;
  }
  try {
    await navigator.serviceWorker.register("/sw.js");
    S.pushSteps.sw = "ok";
  } catch(e){
    S.pushSteps.sw = "fail";
    toast(t("SW 注册失败") + ": " + (e && e.message || e));
    renderNotify(); return;
  }
  try {
    const reg = await navigator.serviceWorker.ready;
    const sub = await reg.pushManager.subscribe({
      userVisibleOnly: true,
      applicationServerKey: urlB64ToUint8Array(S.vapidPublicKey),
    });
    S.pushSteps.subscribe = "ok";
    try {
      await api("/api/push/subscribe", {method:"POST", body: JSON.stringify(sub.toJSON())});
      S.pushSteps.server = "ok";
      toast(t("后台推送已开启（SW 已订阅）"));
    } catch(e){
      S.pushSteps.server = "fail";
      toast(t("权限已授予，但服务端未登记订阅") + " · " + t("重试"));
    }
  } catch(e){
    S.pushSteps.subscribe = "fail";
    toast(t("推送订阅失败") + ": " + (e && e.message || e));
  }
  renderNotify();
}
$("#btnNotifyTask").addEventListener("click", () => {
  const on = lsGet("tarmac.notifyTask", "0") === "1";
  lsSet("tarmac.notifyTask", on ? "0" : "1");
  renderNotify();
});
$("#btnNotifyTest").addEventListener("click", testNotify);
$("#btnTaskDispatch").addEventListener("click", async () => {
  const kind = $("#task-kind").value;
  const cwdEl = $("#task-cwd"), promptEl = $("#task-prompt");
  const cwd = cwdEl.value.trim();
  const prompt = promptEl.value.trim();
  // P2-10 acceptance #1: field-level validation — highlight and focus the
  // first missing field instead of one generic toast.
  const missing = [];
  if (!cwd) missing.push(cwdEl);
  if (!prompt) missing.push(promptEl);
  if (missing.length){
    missing.forEach(el => el.setAttribute("aria-invalid", "true"));
    missing[0].focus();
    toast(missing.length === 2 ? t("请输入新任务内容")
      : (missing[0] === cwdEl ? t("请选择或输入工作目录") : t("请输入任务内容")));
    return;
  }
  const btn = $("#btnTaskDispatch");
  btn.disabled = true;
  try {
    await api("/api/tasks", {method:"POST", body: JSON.stringify({agentKind: kind, cwd, prompt}),
      idempotencyKey: "task-dispatch-" + crypto.randomUUID()});
    toast(t("任务已入队"));
    promptEl.value = "";
    cwdEl.removeAttribute("aria-invalid"); promptEl.removeAttribute("aria-invalid");
    // 记住本次工作目录并刷新最近下拉（失败不阻塞派发）。
    try {
      await api("/api/fs/recent", {method:"POST", body: JSON.stringify({path: cwd})});
      await refreshRecentCWD();
      $("#cwd-recent-select").value = cwd;
    } catch(e){}
    refreshTasks();
  } catch(e){ toast(friendlyError(e)); }
  finally { btn.disabled = false; }
});
// P2-10 ①: a typed character clears the field-level highlight.
["#task-cwd","#task-prompt"].forEach(sel => {
  const el = $(sel);
  if (el) el.addEventListener("input", () => el.removeAttribute("aria-invalid"));
});

/* ---------- 工作目录：PC 原生选取框 + Web <input webkitdirectory> 降级 ---------- */
$("#cwd-recent-select").addEventListener("change", () => {
  const v = $("#cwd-recent-select").value;
  if (v) $("#task-cwd").value = v;
});
$("#btnPickCwd").addEventListener("click", async () => {
  try {
    let picked = null;
    if (window.tarmac && window.tarmac.pickDirectory){
      picked = await window.tarmac.pickDirectory();
    } else {
      // Web 降级：浏览器拿不到绝对文件系统路径，改用服务端只读目录浏览器
      // （/api/fs/roots + /api/fs/list）选取真实绝对路径。
      picked = await openFSBrowser();
    }
    if (picked){
      $("#task-cwd").value = picked;
      try {
        await api("/api/fs/recent", {method:"POST", body: JSON.stringify({path: picked})});
        await refreshRecentCWD();
      } catch(e){ /* 记忆失败不阻塞派发 */ }
    }
  } catch(e){ toast(friendlyError(e)); }
});

/* 重新拉取最近路径，填充 datalist + 显式下拉 */
async function refreshRecentCWD(){
  const rr = await api("/api/fs/recent");
  const list = rr.recent || [];
  const dl = $("#cwd-recent"), sel = $("#cwd-recent-select");
  dl.innerHTML = "";
  sel.innerHTML = '<option value="" data-i18n="tasks.recent">最近路径…</option>';
  for (const p of list){
    const o = document.createElement("option"); o.value = p; dl.appendChild(o);
    const so = document.createElement("option"); so.value = p; so.textContent = p; sel.appendChild(so);
  }
  localize();
}

/* ---------- Web 降级目录浏览器（服务端只读，返回真实绝对路径） ---------- */
let fsCurrent = "";
let fsParent = "";
let fsResolver = null;

function fsFinish(value){
  const resolve = fsResolver;
  fsResolver = null;
  $("#fsModal").classList.add("hidden");
  if (resolve) resolve(value);
}

async function fsBrowse(path){
  try {
    const j = await api("/api/fs/list?path=" + encodeURIComponent(path));
    fsCurrent = j.path || path;
    fsParent = j.parent || "";
    $("#fsPath").textContent = fsCurrent;
    const jump = $("#fsJump");
    if (jump && document.activeElement !== jump) jump.value = fsCurrent;
    $("#fsUp").disabled = !fsParent;
    const box = $("#fsList");
    box.innerHTML = "";
    const entries = j.entries || [];
    if (!entries.length){
      const d = document.createElement("div");
      d.className = "mono";
      d.style.padding = "10px";
      d.textContent = (lang === "zh-CN") ? "(无子目录)" : (t("fs.empty") || "(no subfolders)");
      box.appendChild(d);
      return;
    }
    for (const e of entries){
      const b = document.createElement("button");
      b.type = "button";
      b.className = "btn";
      b.style.cssText = "display:block;width:100%;text-align:left;margin:3px 0;border-radius:0;border-left:0;border-right:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap";
      b.textContent = "📁 " + e.name;
      b.title = e.path;
      b.addEventListener("click", () => fsBrowse(e.path));
      box.appendChild(b);
    }
  } catch(e){ toast(friendlyError(e)); }
}

async function openFSBrowser(){
  return new Promise(async resolve => {
    fsResolver = resolve;
    const modal = $("#fsModal");
    modal.classList.remove("hidden");
    localize();
    // 盘符快捷入口
    try {
      const r = await api("/api/fs/roots");
      const roots = r.roots || [];
      const box = $("#fsRoots");
      box.innerHTML = "";
      for (const root of roots){
        const b = document.createElement("button");
        b.type = "button";
        b.className = "btn";
        b.style.cssText = "padding:4px 10px;font-size:12px";
        b.textContent = root;
        b.addEventListener("click", () => fsBrowse(root));
        box.appendChild(b);
      }
    } catch(e){ /* 非致命 */ }
    const start = ($("#task-cwd").value || "").trim();
    if (start) await fsBrowse(start);
    else {
      try {
        const r = await api("/api/fs/roots");
        const first = (r.roots || [])[0];
        if (first) await fsBrowse(first);
        else { fsCurrent = ""; $("#fsPath").textContent = ""; $("#fsList").innerHTML = ""; }
      } catch(e){}
    }
  });
}

$("#btnPairRetry").addEventListener("click", async () => {
  const btn = $("#btnPairRetry");
  btn.disabled = true;
  try {
    const res = await tryAutoPair();
    if (res.ok) await initialLoad();
    else if (res.reason === "rebound") handleRebind();
    else showPairNotice(res.message || pairFailureMessage("invalid_pairing_secret", ""), true);
  } finally { btn.disabled = false; }
});
$("#authForm").addEventListener("submit", async e => {
  e.preventDefault();
  const btn = $("#btnAuthSubmit");
  btn.disabled = true;
  try { await consoleLogin($("#authCode").value); }
  catch(err){
    if (err && err.code === "login_throttled" && err.retryAfter > 0) startAuthCooldown(err.retryAfter);
    else $("#authError").textContent = friendlyError(err);
  }
  finally { if (!authCooldownTimer) btn.disabled = false; }
});
$("#fsUp").addEventListener("click", () => { if (fsParent) fsBrowse(fsParent); });
// P2-7 (R3-F2): type a path, press Enter, jump straight there.
$("#fsJump").addEventListener("keydown", e => {
  if (e.key !== "Enter") return;
  const v = e.target.value.trim();
  if (v) fsBrowse(v);
});
$("#fsChoose").addEventListener("click", () => fsFinish(fsCurrent || null));
$("#fsCancel").addEventListener("click", () => fsFinish(null));
$("#fsClose").addEventListener("click", () => fsFinish(null));
$("#fsModal").addEventListener("click", e => { if (e.target === $("#fsModal")) fsFinish(null); });
$("#btnTasksRefresh").addEventListener("click", refreshTasks);
$("#taskFilter").addEventListener("change", e => { S.taskFilter = e.target.value; renderTasks(); });
$("#btnTimelineHistory").addEventListener("click", () => loadEventHistory(false));
$("#btnTimelineReset").addEventListener("click", resetEventTimeline);
$("#btnEventsCsv").addEventListener("click", exportEventsCSV);
const refreshRuleViews = () => { refreshRules(); refreshApprovalMemory(); refreshApprovals(); };
$("#btnRulesRefresh").addEventListener("click", refreshRuleViews);
$("#btnRulesCsv").addEventListener("click", () => downloadApiFile("/api/rules/export" + ruleQuery(), "agenttarmac-rules.csv"));
$("#btnMemoryCsv").addEventListener("click", () => downloadApiFile("/api/approval-memory/export" + ruleQuery(), "agenttarmac-approval-memory.csv"));
let ruleSearchTimer;
$("#ruleSearch").addEventListener("input", () => { clearTimeout(ruleSearchTimer); ruleSearchTimer = setTimeout(refreshRuleViews, 250); });
$("#ruleScopeFilter").addEventListener("change", refreshRuleViews);
$("#editForm").addEventListener("submit", saveEditor);
$("#editCancel").addEventListener("click", closeEditor);
$("#editModal").addEventListener("click", e => { if (e.target === $("#editModal")) closeEditor(); });
$("#eventTypeFilter").addEventListener("change", e => {
  S.eventFilterType = e.target.value || "all";
  S.eventCursor = ""; S.eventHasMore = false;
  renderTimeline();
  loadEventHistory(true);
});
$("#eventSessionFilter").addEventListener("change", e => {
  S.eventFilterSession = e.target.value || "all";
  S.eventCursor = ""; S.eventHasMore = false;
  renderTimeline();
  loadEventHistory(true);
});
async function copyText(text){
  try {
    if (navigator.clipboard && window.isSecureContext) await navigator.clipboard.writeText(text);
    else {
      const ta = document.createElement("textarea");
      ta.value = text; ta.style.position = "fixed"; ta.style.opacity = "0";
      document.body.appendChild(ta); ta.focus(); ta.select(); ta.setSelectionRange(0, ta.value.length);
      if (!document.execCommand("copy")) throw new Error("copy denied");
      ta.remove();
    }
    return true;
  } catch(e){ return false; }
}

$("#btnTokenCopy").addEventListener("click", async () => {
  const ok = await copyText(TOKEN || "");
  toast(t(ok ? "访问 token 已复制" : "复制失败，请手动选择"));
});
$("#btnQueuePause").addEventListener("click", async e => {
  const btn = e.currentTarget; btn.disabled = true;
  try { await api("/api/tasks/queue/pause", {method:"POST", idempotencyKey: "queue-pause-" + crypto.randomUUID()}); S.tasksPaused = true; renderTasks(); toast(t("已暂停派发")); } catch(err){ toast(friendlyError(err)); }
  finally { btn.disabled = false; }
});
$("#btnQueueResume").addEventListener("click", async e => {
  const btn = e.currentTarget; btn.disabled = true;
  try { await api("/api/tasks/queue/resume", {method:"POST", idempotencyKey: "queue-resume-" + crypto.randomUUID()}); S.tasksPaused = false; renderTasks(); refreshTasks(); toast(t("已恢复派发")); } catch(err){ toast(friendlyError(err)); }
  finally { btn.disabled = false; }
});
document.addEventListener("click", e => {
  const a = e.target.closest('[data-action="taskRetry"]');
  if (a && !a.disabled){
    a.disabled = true; // P1-8 acceptance #4: double-click cannot double-submit
    api("/api/tasks/" + encodeURIComponent(a.dataset.id) + "/retry", {method:"POST",
      idempotencyKey: "task-retry-" + a.dataset.id + "-" + crypto.randomUUID()})
      .then(() => { toast(t("重试已入队")); refreshTasks(); })
      .catch(err => toast(friendlyError(err)))
      .finally(() => { a.disabled = false; });
  }
  const c = e.target.closest('[data-action="taskCancel"]');
  if (c && !c.disabled){
    c.disabled = true;
    api("/api/tasks/" + encodeURIComponent(c.dataset.id) + "/cancel", {method:"POST",
      idempotencyKey: "task-cancel-" + c.dataset.id + "-" + crypto.randomUUID()})
      .then(() => { toast(t("已取消")); refreshTasks(); })
      .catch(err => toast(friendlyError(err)))
      .finally(() => { c.disabled = false; });
  }
});
$("#btnContinueCancel").addEventListener("click", closeContinue);
$("#btnContinueSend").addEventListener("click", sendContinue);
$("#btnAgentConfigsRefresh").addEventListener("click", refreshAgentConfigs);
// O5 (v0.5): attachMode drives which fields are shown (and the hook caveat).
$("#cfgAttachMode").addEventListener("change", syncCfgMode);
syncCfgMode();
$("#agentConfigForm").addEventListener("reset", () => setTimeout(syncCfgMode, 0));
$("#agentConfigForm").addEventListener("submit", async ev => {
  ev.preventDefault();
  const err = $("#cfgError");
  if (err) err.textContent = "";
  const body = {
    kind: $("#cfgKind").value.trim(),
    displayName: $("#cfgDisplayName").value.trim(),
    attachMode: $("#cfgAttachMode").value,
    connectCommand: $("#cfgConnectCommand").value.trim(),
    hookEvent: $("#cfgHookEvent").value.trim(),
    enabled: !!($("#cfgEnabled") && $("#cfgEnabled").checked),
  };
  const btn = $("#agentConfigForm button[type='submit']");
  if (btn) btn.disabled = true;
  try {
    await api("/api/agent-configs", {method:"POST", body: JSON.stringify(body), idempotencyKey:"agent-config-add-" + body.kind + "-" + crypto.randomUUID()});
    $("#agentConfigForm").reset();
    toast(t("配置已添加"));
    refreshAgentConfigs();
  } catch(e){
    const msg = agentConfigError(e);
    if (err) err.textContent = msg; else toast(msg);
  } finally { if (btn) btn.disabled = false; }
});

document.addEventListener("keydown", e => {
  if (e.target.matches("textarea,input")) {
    if (e.key === "Escape") e.target.blur();
    return;
  }
  if (!$("#fsModal").classList.contains("hidden")){
    if (e.key === "Escape") fsFinish(null);
    return;
  }
  if (!$("#denyModal").classList.contains("hidden")){
    if (e.key === "Escape") closeDeny();
    return;
  }
  const k = e.key;
  // Approval shortcuts act on the desk only; otherwise typing 1–4 or j/k on
  // another view silently decides a request the user cannot even see.
  const deskVisible = !!$("#view-desk") && !$("#view-desk").classList.contains("hidden");
  if (!deskVisible) return;
  if (k === "1" || k === "2" || k === "3" || k === "4"){
    const id = S.selected || [...S.pending.keys()][0];
    if (!id) return;
    const map = {1:"allow", 2:"allowSession", 3:"allowAlways", 4:"deny"};
    if (map[k] === "deny") openDeny(id); else decide(id, map[k]);
    e.preventDefault();
    return;
  }
  if (k === "j" || k === "ArrowDown"){
    const ids = [...S.pending.keys()];
    if (!ids.length) return;
    const i = ids.indexOf(S.selected);
    S.selected = ids[Math.min(ids.length-1, i+1)];
    renderQueue();
    // P2-9 ②: focus follows the selection so the next j/k and 1-4 keys keep
    // working and screen readers announce the move.
    const el = $("#queue .strip.sel");
    if (el){ try { el.focus({preventScroll:true}); } catch(e){} }
    e.preventDefault();
  }
  if (k === "k" || k === "ArrowUp"){
    const ids = [...S.pending.keys()];
    if (!ids.length) return;
    const i = ids.indexOf(S.selected);
    S.selected = ids[Math.max(0, i-1)];
    renderQueue();
    const el = $("#queue .strip.sel");
    if (el){ try { el.focus({preventScroll:true}); } catch(e){} }
    e.preventDefault();
  }
});

/* ---------- boot ---------- */
$("#cfgAddr").textContent = location.host;
$("#cfgToken").textContent = TOKEN ? TOKEN.slice(0,4) + "…" + TOKEN.slice(-4) : "—";
/* Build identity (vibe-opt #2): tag + short commit + build time, so a local
   "dev" build is never mistaken for a release and two builds of one tag are
   distinguishable. */
$("#cfgVersion").textContent = (BOOT.version || "—")
  + (BOOT.commit ? " · " + BOOT.commit : "")
  + (BOOT.buildTime && BOOT.buildTime !== "unknown" ? " · " + BOOT.buildTime : "");
$("#cfgStartedAt").textContent = BOOT.startedAt ? t("进程启动于") + " " + new Date(BOOT.startedAt * 1000).toLocaleString() : "—";
$("#slVer").textContent = (BOOT.version || "") + (BOOT.commit ? "+" + BOOT.commit : "");
$("#stDaemon").textContent = "online";

function startConsole(){
  if (!S.bc) setupCrossTabSync();
  localize();
  renderAll();
  refreshSessions();
  connect();
  $("#cfgToken").textContent = TOKEN ? TOKEN.slice(0,4) + "…" + TOKEN.slice(-4) : "—";
  // Refresh before the 8h server-side TTL. Rotation is transparent to the UI.
  // The timer is installed once and restarted (never stacked) on rotation.
  if (!S.renewTimer) restartRenewalTimer();
}

// Authoritative ledger rebuild: events/sessions/agents/rules from REST, then
// pending + clarifications rebuilt from the ring + SQLite, then a full render.
// Shared by first paint AND WS reconnect: a daemon switch must not leave the
// previous instance's pending approvals or events on screen (V3b: the reconnect
// refresh only re-fetched sessions, so a stale 待放行 badge survived because
// S.pending is rebuilt exclusively here).
async function rebuildLedger(){
  try {
    const [ev, se, ag, ru] = await Promise.all([
      api("/api/events"), api("/api/sessions"), api("/api/agents"), api("/api/rules")
    ]);
    S.events = (ev.events || []);
    // Rebuild the dedupe ledger from the new ring too: keys from a previous
    // instance must not suppress this one's live events on an id collision.
    S.seenEventKeys = new Set();
    for (const e of S.events) {
      e._ts = Date.parse(e.ts) || Date.now();
      const key = eventDedupeKey(e);
      if (key) S.seenEventKeys.add(key);
    }
    S.sessions = (se.sessions || []).map(s => ({
      id: s.id, kind: s.agentKind || "claude_code", version: "", instance: INSTANCE,
      cwd: s.cwd, turns: s.turns, state: mapState(s.status), rawStatus: s.status,
      title: s.title || "", origin: s.origin || "managed", parent: s.parentSessionId || "",
      tokensIn: s.inputTokens || 0, tokensOut: s.outputTokens || 0,
      answer: s.answer || "", agentSessionId: s.agentSessionId || "",
      last: (s.updatedAt || 0) * 1000, created: (s.createdAt || 0) * 1000
    }));
    S.agents = ag.agents || [];
    S.rules = ru.rules || [];
    // rebuild pending from unresolved permission_request events in the ring
    // Rebuild the ledger from the authoritative ring + SQLite. Reset first so
    // a re-login after expiry cannot resurrect a previously resolved request.
    S.pending = new Map(); S.selected = null;
    S.resolvedIds = new Set();
    for (const e of S.events) if (e.type === "permission_resolved") S.resolvedIds.add(e.payload?.request_id);
    for (const e of S.events){
      if (e.type === "permission_request" && !S.resolvedIds.has(e.payload?.request_id)){
        const p = e.payload || {};
        S.pending.set(p.request_id, Object.assign({}, p, {agent: e.agent, session_id: e.session_id, ts: e.ts}));
      }
    }
    // ENV-3: pendings that predate the ring (daemon restart) survive in
    // SQLite — merge them so the operator never loses an awaiting decision.
    // DB rows carry the pattern, not the full command text (ring-only).
    try {
      const pr = await api("/api/permission-requests?outcome=pending");
      for (const r of (pr.permissionRequests || [])){
        // REST is authoritative even for ids the event replay already added:
        // replayed frame cards are built with decision buttons, but the DB
        // row knows capabilities.deducible — a pre-restart request without
        // command context must render view-only, not offer decisions that
        // the server will refuse.
        if (!S.resolvedIds.has(r.requestId)) S.pending.set(r.requestId, pendingFromDTO(r));
      }
    } catch(err){}
    // O4 (PRD v0.5): rebuild pending clarifications from the ring so a
    // reload/reconnect keeps answerable cards instead of dropping them.
    // A request stays open only until its clarification_resolved marker.
    S.clarifications = new Map(); S.selectedClarification = null;
    const resolvedClars = new Set();
    // Only sessions still awaiting input own an actionable clarification. A
    // request from a session that has since finished/interrupted must not
    // resurrect as a permanent pending card and badge after a reload.
    const awaitingClar = new Set(S.sessions.filter(s => s.rawStatus === "awaiting_input").map(s => s.id));
    for (const e of S.events){
      if (e.type === "clarification_resolved") resolvedClars.add(e.payload?.requestId || e.payload?.request_id);
    }
    for (const e of S.events){
      if (e.type !== "clarification_request") continue;
      const p = e.payload || {};
      const rid = p.requestId || p.request_id || "";
      if (!rid || resolvedClars.has(rid)) continue;
      if (!awaitingClar.has(p.sessionId || e.session_id || "")) continue;
      S.clarifications.set(rid, {
        requestId: rid, sessionId: p.sessionId || e.session_id || "",
        agentKind: p.agentKind || "", question: p.question || "", cwd: p.cwd || "",
        ts: e.ts, rebuilt: true,
      });
    }
    // R10 (PRD v0.5): an answered-but-undelivered clarification must survive
    // a reload as a read-only record — otherwise the "回答已记录" card
    // vanishes while the session may still look awaiting, with no trail.
    // Delivered=true answers need no record: the agent got the answer and the
    // session status tells the rest. The session-side awaiting filter does
    // NOT apply here — the whole point is keeping the record after the
    // session moved on or went stale.
    const reqByRid = new Map();
    for (const e of S.events){
      if (e.type !== "clarification_request") continue;
      const rp = e.payload || {};
      const rid = rp.requestId || rp.request_id || "";
      if (rid) reqByRid.set(rid, e);
    }
    for (const e of S.events){
      if (e.type !== "clarification_resolved") continue;
      const p = e.payload || {};
      const rid = p.request_id || p.requestId || "";
      if (!rid || p.delivered !== false || S.clarifications.has(rid)) continue;
      const req = reqByRid.get(rid);
      const rp = (req && req.payload) || {};
      S.clarifications.set(rid, {
        requestId: rid,
        sessionId: (req && (rp.sessionId || req.session_id)) || e.session_id || "",
        agentKind: rp.agentKind || "", question: rp.question || "", cwd: rp.cwd || "",
        ts: (req && req.ts) || e.ts,
        answered: true, delivered: false, answer: p.answer || "",
        result: t("回答已记录，但未送达：请在原会话窗口跟进该任务"),
      });
    }
    if (S.clarifications.size) S.selectedClarification = [...S.clarifications.keys()][0];
    if (S.pending.size && !S.selected) S.selected = [...S.pending.keys()][0];
    renderAll();
  } catch(e){ toast(friendlyError(e)); }
}

async function initialLoad(){
  await rebuildLedger();

  /* ---------- 最近工作目录记忆 ---------- */
  try {
    await refreshRecentCWD();
    const first = $("#cwd-recent-select option:not([value=''])");
    if (first) $("#task-cwd").value = first.value;
  } catch(e){ /* 非致命：忽略，用户仍可手动/原生选取 */ }

  startConsole();
  refreshApprovalMemory(); refreshApprovals(); refreshAgentConfigs();
  loadNotifyStatus(); // fire-and-forget; must never break the first paint

  /* ---------- terminal (local xterm.js + FitAddon + ConPTY + WS) ---------- */
  // P2-9 ①: restore the operator's view from location.hash once, after all
  // data is loaded — F5 on #sessions/<id> must land back on that context.
  restoreFromHash();
  // One-time UI wiring. A session-expiry re-login must not create a second
  // Terminal in the same container or re-register the toolbar listeners.
  if (S.termInit) return;
  S.termInit = true;
  // xterm.js 5.5 + addon-fit are served locally from /vendor (no CDN, works
  // offline and on mobile). Manual WS binding: onData -> WS.send, onmessage ->
  // term.write. xterm 2.x helpers (term.fit / term.attach) no longer exist.
  let term = null, fitAddon = null, termWs = null, termSessionId = null, termAttach = false;
  const termContainer = document.getElementById('termContainer');
  const termStatus = document.getElementById('termStatus');
  const termSessionEl = document.getElementById('termSession');

  if (typeof Terminal === "undefined"){
    if (termStatus){ termStatus.textContent = "xterm.js 未加载（本地资源缺失）"; termStatus.style.color = "var(--red)"; }
  } else {
    term = new Terminal({cursorBlink:true,fontSize:13,fontFamily:'var(--mono)',theme:{background:'#000000'},allowTransparency:false});
    if (typeof FitAddon !== "undefined" && FitAddon.FitAddon){
      fitAddon = new FitAddon.FitAddon();
      term.loadAddon(fitAddon);
    }
    term.open(termContainer);
    const fitTerm = () => {
      if (fitAddon){ try { fitAddon.fit(); } catch (_) {} }
      else { try { term.resize(80, 24); } catch (_) {} }
    };
    fitTerm();
    window.addEventListener('resize', fitTerm);
    term.onData(d => {
      if (termWs && termWs.readyState === WebSocket.OPEN){
        termWs.send(new TextEncoder().encode(d));
      }
    });
  }

  // P1-6 terminal state machine: 连接中… → (ready frame) 已连接 →
  // 已断开 · 重试. Server errors arrive as {"type":"error","reason"} frames
  // after upgrade and are displayed verbatim next to a 重试 button.
  let termLastSessionId = null;
  function setTermUI(status, color, opts){
    opts = opts || {};
    termStatus.textContent = status;
    termStatus.style.color = color;
    const retry = $("#btnTermRetry"), reason = $("#termReason");
    if (retry) retry.classList.toggle("hidden", !opts.retry);
    if (reason) reason.textContent = opts.reason || "";
  }
  function openTerminal(sessionId){
    if (!term){
      toast(t("终端组件未加载"));
      return;
    }
    if (termWs && termWs.readyState === WebSocket.OPEN) termWs.close();
    termSessionId = sessionId;
    termLastSessionId = sessionId;
    termSessionEl.textContent = sessionId;
    term.clear();
    termAttach = false;
    setTermUI(t("连接中…"), "var(--amber)");
    setView("terminal");
    if (fitAddon){ try { fitAddon.fit(); } catch (_) {} }
    const base = BASE ? ((location.protocol === "https:" ? "wss://" : "ws://") + location.host + BASE) : (BOOT.addr || ("ws://" + location.host + "/ws")).replace(/^http/,"ws").replace(/\/ws$/,"");
    const wsUrl = base + "/api/sessions/" + encodeURIComponent(sessionId) + "/terminal-ws?token=" + encodeURIComponent(TOKEN);
    termWs = new WebSocket(wsUrl);
    termWs.binaryType = "arraybuffer";
    termWs.onopen = () => { /* real state arrives with the ready/error frame */ };
    termWs.onmessage = ev => {
      // P1-6 protocol frames are small JSON text; everything else is PTY bytes.
      if (typeof ev.data === "string" && ev.data.startsWith(`{"type":`)){
        try {
          const frame = JSON.parse(ev.data);
          if (frame.type === "ready"){
            termAttach = true;
            setTermUI(t("已连接"), "var(--green)");
            term.focus();
          } else if (frame.type === "error"){
            setTermUI(t("已断开 · 重试"), "var(--red)", {retry:true, reason: frame.reason || t("终端连接失败")});
          }
          return;
        } catch(e){ /* fall through: treat as PTY output */ }
      }
      let data;
      if (ev.data instanceof ArrayBuffer) data = new Uint8Array(ev.data);
      else if (typeof ev.data === "string") data = new TextEncoder().encode(ev.data);
      else return;
      term.write(new TextDecoder().decode(data));
    };
    termWs.onerror = () => {};
    termWs.onclose = () => {
      const failed = !termAttach;
      termAttach = false; termWs = null;
      if (failed) setTermUI(t("已断开 · 重试"), "var(--red)", {retry:true, reason: t("终端连接失败")});
      else setTermUI(t("已断开 · 重试"), "var(--muted)", {retry:true});
    };
  }
  $("#btnTermRetry")?.addEventListener("click", () => { if (termLastSessionId) openTerminal(termLastSessionId); });
  $("#btnTermBack")?.addEventListener("click", () => setView("sessions"));

  document.getElementById('btnTermClear').addEventListener('click', () => { if (term) term.clear(); });
  document.getElementById('btnTermFocus').addEventListener('click', () => { if (term) term.focus(); });

}
async function boot(){
  if (TOKEN) {
    initialLoad();
  } else if (pairSecret()) {
    const res = await tryAutoPair();
    if (res.ok) await initialLoad();
    else if (res.reason === "rebound") handleRebind();
    else showPairNotice(res.message || pairFailureMessage("invalid_pairing_secret", ""), true);
  } else {
    showAuth();
  }
}
boot();
// 假活检测需要时钟推进：每 30s 重算状态丸（PRD F4）。
// P2-9 ③: only the time-dependent regions re-render — a full renderAll here
// used to wipe focus, open session details and row-flash animations.
setInterval(() => { if (TOKEN && S.sessions.length){ renderSessions(); renderCounts(); } }, 30000);

/* #1 dev hot update: in dev mode the daemon hashes the console sources and the
   page reloads itself when an edit lands, so no rebuild or manual refresh. */
if (BOOT.dev) {
  let devHash = null;
  setInterval(() => {
    fetch("/api/dev/assets", {credentials: "same-origin"})
      .then(r => (r.ok ? r.json() : null))
      .then(j => {
        if (!j || !j.hash) return;
        if (devHash && j.hash !== devHash) location.reload();
        devHash = j.hash;
      })
      .catch(() => {});
  }, 1500);
}