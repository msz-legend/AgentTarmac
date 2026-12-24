<p align="center">
  <img src="docs/assets/logo.svg" alt="AgentTarmac — ローカルファーストの AI エージェント承認ゲートウェイ" width="112">
</p>

<h1 align="center">AgentTarmac</h1>

<p align="center">
  <strong>ローカルファーストの AI エージェント統合ホスティング & 承認ゲートウェイ。</strong><br>
  Claude Code / Codex などの ACP エージェントを自分のマシンで動かし、危険な操作は一旦あなたの承認を待ち、すべての操作を記録に残します。
</p>

<p align="center">
  <img src="https://img.shields.io/badge/Go-1.26%2B-00ADD8?logo=go" alt="Go 1.26 以降">
  <img src="https://img.shields.io/badge/runtime-local%20first-FFB000" alt="ローカルファースト実行時">
  <img src="https://img.shields.io/badge/protocol-ACP-7C3AED" alt="ACP プロトコル対応">
  <img src="https://img.shields.io/badge/platform-Windows%20first-1E90FF" alt="Windows ファースト">
  <img src="https://img.shields.io/badge/license-MIT-2EA043" alt="MIT ライセンス">
</p>

<p align="center">
  <img src="docs/assets/hero.svg" alt="AgentTarmac 製品イメージ：ローカル daemon、承認デスク、タスクボード、承認ゲート" width="900">
</p>

<p align="center">
  <a href="#クイックスタート"><b>3 分で開始</b></a> ·
  <a href="#なぜ-agenthub-なのか"><b>その理由</b></a> ·
  <a href="#api-早見表"><b>API 早見表</b></a> ·
  <a href="#よくある質問"><b>FAQ</b></a>
</p>

<p align="center">
  <a href="README.en.md">English</a> · <a href="README.md">简体中文</a> · <b>日本語</b>
</p>

---

## なぜ AgentTarmac なのか？

エージェントは仕事が得意です。コードを読み、ファイルを書き換え、コマンドを実行し、タスクを続行する。問題は——**一体何を変更したのか？ あなたに事前に確認したのか？ 問題が起きた後に追跡できるのか？** ということです。

AgentTarmac はその答えを 1 つのローカルコンソールにまとめます：

- 🛡️ **高危険度の操作は必ず停止**：`rm -rf`、`format`、`reg`、`-EncodedCommand`、パイプ実行、force push などは決して黙って通過しません。
- 🧠 **承認メモリで邪魔を減らす**：低危険度は受動的に記録、中危険度はまずメモリを参照、高危険度は毎回人間が確認。
- 🗂️ **セッションとタスクを 1 か所に**：統合ボードでdispatch、続行、一時停止、フィルタ、書き出し。
- 📡 **リアルタイムイベントストリーム**：決定・通知・ルール変更を WebSocket で配信。
- 🔒 **データは端末の外に出ない**：既定では `127.0.0.1:8799` のみ listen、SQLite WAL 保存、長期トークンを HTML に注入しません。
- 🤖 **複数エージェントの接続**：Claude Code / Codex / opencode / hermes が ACP コネクタ経由で同じゲートに集約。
- 📱 **QR スキャンでペアリング**：Android アプリが QR を読み取ってペアリング。LAN 直接接続も自前リレー経由も可能で、外出先からでも自宅のエージェントを見守れます。

これはいわば、マシン上のエージェントのための「ブレーキ付き当直室」です。エージェントは働き続け、アクセルを踏むタイミングはあなたが決めます。

## できること

### 1. 承認ゲート：危険な操作は一旦止まる

![AgentTarmac 承認リスク階層の図](docs/assets/feature-approval.svg)

承認の選択肢：`今回のみ許可` / `このセッション内で許可` / `恒久許可（再確認が必要）` / `今回のみ拒否` / `恒久拒否（再確認が必要）`。恒久的な決定は `approval_memory` に書き込まれ、`(agent_kind, tool, command_pattern)` ごとに分離されます。コンソールから照会・編集・フィルタ・書き出し・取り消しが可能です。

![AgentTarmac の承認デスク。高危険度の承認カードと操作を表示](docs/assets/console-approval.png)

### 2. タスクボード：dispatch・一時停止・続行をまとめて

![AgentTarmac タスクボードの図](docs/assets/feature-board.svg)

dispatch 時に作業ディレクトリを選び、最近のパスを再利用し、dispatch を一時停止して再開まで待機キューに入れられます。タスク状態・エラー理由・セッションの関連付けが同じ行で分かります。

![AgentTarmac のタスクボード。タスク一覧、dispatch フォーム、一時停止状態を表示](docs/assets/console-board.png)

### 3. セッションセンター：すべての文脈はローカルに

セッション一覧は状態ごとに集約され、詳細展開・続行・フォーク続行・JSON / Markdown アーカイブ書き出しに対応しています。応答不明と管理対象セッションは明確にラベル表示されます。

![AgentTarmac のセッションセンター。セッション一覧と詳細を表示](docs/assets/console-sessions.png)

### 4. 通知と監査：終わったら知らせ、やったら記録

デスクトップ通知、Service Worker プッシュ、Feishu ボット、WeCom（企業微信）AI ボット / グループボットに対応し、通知ポリシーは共通です。高危険度の承認とセッション失敗は即時プッシュ、タスク完了はオン/オフ可能、30 秒のサイレントウィンドウ、24 時間の重複排除。すべての決定は `approval_history` に入り、条件検索と書き出しが可能です。

![AgentTarmac のローカルファースト構成図：daemon、ACP エージェント、SQLite、監査記録](docs/assets/feature-local.svg)

![AgentTarmac の設定ページ。通知チャネル、保持期間、セキュアなログイン状態を表示](docs/assets/console-settings.png)

### 5. スマホペアリング：QR をスキャンして同じ当直室へ

Android アプリ（`android/` からビルド、または Releases の APK）をインストールし、daemon が発行するペアリング QR をスキャンすればコンソールに接続できます。QR には安定した `hubID` と長寿命のペアリングシークレットが含まれ、エントリは LAN 直接アドレスでも自前リレー経由でも構いません——外出先から自宅の daemon につながります。ペアリングシークレットはスマホ側では Android Keystore、デスクトップ側では OS 資格情報ストアで暗号化され、平文で保存されません。コンソールの「再バインド」でシークレットをローテーションすると旧端末は即時に無効化され、無効な QR をスキャンしてもスマホに保存済みの正常なペアリングは上書きされません。

## クイックスタート

### 方法 A：ビルド済みバイナリをダウンロード（Go 不要）

[Releases](../../releases) から `AgentTarmac-vX.Y.Z-windows-amd64.zip` をダウンロードして展開し：

```powershell
.\agenthubd.exe
# コンソールが使い捨てのブートストラップコードを表示します。http://127.0.0.1:8799/ を開いて入力してください
```

初回起動時に daemon API トークンを生成し、OS の資格情報ストア（Windows 資格情報マネージャー、サービス名 `AgentHub`、ユーザー `api-token`）へ保存します。`data\token` は既定では書き出しません。コンソールはブートストラップコードをブラウザセッショントークンへ交換します。セッショントークンは `sessionStorage` にのみ保存され、8 時間有効（絶対上限 24 時間）、リフレッシュでローテーション、ログアウトで失効します。daemon の再起動ですべてのブラウザセッションが無効になります。

### 方法 B：ソースからビルド（Go 1.26+）

```powershell
# 1. daemon を起動（トークンは OS 資格情報ストアへ。起動ログに使い捨てブートストラップコードを表示）
go build -o agenthubd.exe ./cmd/agenthubd
.\agenthubd.exe

# 2. コンソールを開き、起動ログ内のブートストラップコードを入力
#    http://127.0.0.1:8799/
```

コンソールへのログインは 5 回連続で失敗すると、接続元 IP 単位で 15 分間スロットルされます。レスポンスには `Retry-After` と構造化エラーが含まれ、フロントエンドはローカライズされたカウントダウンを表示します。

オプション引数：

| 引数 | 既定値 | 説明 |
|------|--------|------|
| `-addr` | `127.0.0.1:8799` | listen アドレス（既定はループバックのみ） |
| `-data` | `data` | SQLite・監査・通知・状態ファイルのディレクトリ（トークンは既定でファイル保存しません） |
| `-token` / `$AGENTHUB_TOKEN` | OS 資格情報ストアまたは自動生成 | CLI/コネクタが使う daemon Bearer トークン |
| `-bootstrap-code` | 自動生成 | Web コンソールの使い捨てログインコード。起動ログに表示され、HTML には書き込まれません |
| `-legacy-token-file` | `false` | 旧クライアント互換：daemon トークンを追加で `<data>/token`（0600）へ書き出す |
| `-retention-days` | `90` | セッション保持日数。`0` でクリーンアップ無効（決定 G） |
| `-feishu-webhook` / `$AGENTHUB_FEISHU_WEBHOOK` | 空 | Feishu カスタムボット webhook（決定 F） |
| `-feishu-secret` / `$AGENTHUB_FEISHU_SECRET` | 空 | Feishu ボットの署名シークレット |
| `-wecom-aibot-id` / `$AGENTHUB_WECOM_AIBOT_ID` | 空 | WeCom **AI ボット**の BotID（長接続、推奨） |
| `-wecom-aibot-secret` / `$AGENTHUB_WECOM_AIBOT_SECRET` | 空 | WeCom AI ボットのシークレット |
| `-wecom-aibot-chat-id` / `$AGENTHUB_WECOM_AIBOT_CHAT_ID` | 空 | 送信先：1 対 1 は userid、グループは chatid |
| `-wecom-aibot-chat-type` / `$AGENTHUB_WECOM_AIBOT_CHAT_TYPE` | `1` | `1`=1 対 1 / `2`=グループ / `0`=フィールド省略 |
| `-wecom-webhook` / `$AGENTHUB_WECOM_WEBHOOK` | 空 | WeCom **グループボット**の完全な webhook URL（旧チャネル） |

既存の平文 `<data>/token` は起動時に OS 資格情報ストアへ移行され、元のファイルは削除されます。移行に失敗した場合はファイルを保持し警告を出します。平文トークンファイルは `-legacy-token-file` を明示的に指定した場合にのみ書き出されます。`AGENTHUB_KEYRING_SERVICE` で資格情報ストアのサービス名を変更できます（テスト・マルチインスタンス向け）。

<details>
<summary><b>WeCom 通知：2 つのプロトコルを混在させないこと</b></summary>

WeCom（企業微信）には互換性のない 2 つのボットプロトコルがあり、設定を取り違えると `93000: invalid webhook url` または `853000: invalid bot_id or secret` が発生します：

| | AI ボット（長接続、推奨） | グループボット（webhook） |
|---|---|---|
| 認証情報 | BotID + Secret | webhook URL（`key=` を含む） |
| プロトコル | `wss://openws.work.weixin.qq.com`：`aibot_subscribe` → `aibot_send_msg` | `POST https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=...` |
| 引数 | `-wecom-aibot-*` の 4 つ | `-wecom-webhook` |
| 前提条件 | ユーザーが対象トークに対象ボットから 1 件以上メッセージを受け取っていること | なし |

```powershell
$env:AGENTHUB_WECOM_AIBOT_ID       = '<BotID>'
$env:AGENTHUB_WECOM_AIBOT_SECRET   = '<Secret>'
$env:AGENTHUB_WECOM_AIBOT_CHAT_ID  = '<userid または chatid>'
$env:AGENTHUB_WECOM_AIBOT_CHAT_TYPE = '1'   # 1 対 1
.\agenthubd.exe
# コンソール「設定 → 通知」でテスト、または：
# POST /api/notify/test   → {"channel":"wecom","ok":true}
```

両チャネルは同じ通知ポリシーを共有します。`GET /api/notify/status` の `wecom_tail` は BotID の末尾 6 文字のみを返し、シークレットは一切表示しません。公式プロトコルは `developer.work.weixin.qq.com/document/path/101463`（レート制限 30 件/分、1000 件/時間、markdown 本文 ≤20480 バイト）。

</details>

### 実際のエージェントを接続する（stdio コネクタ）

```powershell
go build -o agenthub-connect.exe ./cmd/agenthub-connect

# CLI/コネクタは daemon Bearer トークンを使用：-token、$AGENTHUB_TOKEN または OS 資格情報ストアから
$env:AGENTHUB_TOKEN = '<daemon token>'
.\agenthub-connect.exe npx -y @zed-industries/claude-code-acp
```

コネクタの動作：hub→agent コマンド（`session/new` / `session/prompt` / `session/cancel`）は WS の `agent.request` イベントとして agent の stdin へ転送されます。agent の通知はフレームとして保存され、agent が起点となる `session/request_permission` は hub の承認パイプラインを通って、人間の決定が agent 自身の選択肢 id にマッピングされて返ります。`fs/*`、`terminal/*` などのクライアント機能は v1 では明示的に拒否されます（保留で止まりません）。

### デスクトップクライアント（Electron）

[`desktop/README.md`](desktop/README.md) を参照：`npm install && npm start` で daemon を自動起動し、使い捨てブートストラップコード（または既存の daemon トークン）からブラウザの短命セッションを自動取得します。長期トークンを手で貼り付ける必要はありません。

### スマホ接続（Android アプリ）

```powershell
# 1. スマホクライアントをビルド（android/ 内、Android SDK と Gradle が必要）
gradle :app:assembleRelease

# 2. 任意：自前リレー（本番は TLS 必須。開発時は -insecure で平文可）
go build -o agenthub-relay.exe ./cmd/agenthub-relay
.\agenthub-relay.exe -addr :18888 -token <relay-token> -insecure

# 3. daemon をリレーへ外接続で登録（既定はオフ。URL 内の hub id は daemon 側で自動的に整合）
.\agenthubd.exe -relay "ws://<relay-host>:18888/relay/hub/<hubID>?token=<relay-token>"

# 4. スマホアプリでコンソールの「QR ペアリング」をスキャンし、直接またはリレー経由を選択
```

スマホは長期の daemon トークンを持ちません。ペアリング成功で専用のペアリングシークレットと短命セッションを取得し、シークレットのローテーションはコンソールからのみ実行でき、再バインド後の旧シークレットは 401（rebound）を返します。

## 承認モデル（決定 B/C）

| リスク | 動作 |
|--------|------|
| 低（読み取り専用ツール/コマンド） | 受動的に許可、全量を記録 |
| 中（ファイル書き込み、非読み取り専用コマンド） | メモリ未命中なら承認キューへ |
| 高（`rm -rf`、`format`、`reg`、`-EncodedCommand`、パイプ実行、force push…） | **必ず遮断**、自動許可なし、「恒久許可」も提供しない |

承認の選択肢とメモリの動作は前述のとおりです。メモリはエージェント種別ごとに分離されるため、「Claude の許可」が Codex に影響することはありません。

## API 早見表

| エンドポイント | 説明 |
|----------------|------|
| `GET /healthz` | 生存確認（認証不要） |
| `POST /api/auth/session` · `POST /api/auth/refresh` · `POST /api/auth/logout` | 使い捨てブートストラップコード交換 / セッションローテーション / ログアウト |
| `GET /api/pairing/qr` · `POST /api/auth/pair` · `POST /api/pairing/rebind` | スマホペアリング QR / ペアリングシークレットをセッションへ交換 / シークレットのローテーション（旧端末は即時無効） |
| `GET /openapi.json` | OpenAPI 3.1 の完全なインターフェース記述（`scripts/gen-openapi.mjs` が生成。テストでルートとの零ドリフトを保証） |
| `GET /` + `/ws` | Web コンソール / リアルタイムイベントストリーム（WS は `lastSeq` 差分リプレイ対応） |
| `POST /acp/frame` | 入力 ACP フレーム `{agentKind, method, params}` |
| `POST /api/agent-requests` → `POST /api/agent-requests/{id}/response` | hub→agent コマンドバス（コネクタが消費） |
| `POST /api/permission-requests/{id}/decision` | 承認の決定（`confirm=true` で再確認。`Idempotency-Key` 対応） |
| `GET /api/sessions` / `GET /api/sessions/{id}/export` | セッション一覧 / アーカイブ書き出し（JSON、Markdown） |
| `GET /api/rules` · `GET /api/rules/export` · `PUT/DELETE /api/rules/{id}` | 承認ルール照会 / CSV 書き出し / 編集 / 削除（フィルタ・冪等対応） |
| `GET /api/approval-memory` · `GET /api/approval-memory/export` · `PUT/DELETE /api/approval-memory/{id}` | 承認メモリ照会 / CSV 書き出し / 編集 / 削除（フィルタ・冪等対応） |
| `GET /api/approvals` / `GET /api/notifications` | 決定監査 / 通知記録 |
| `GET /api/notify/status` / `POST /api/notify/test` | 通知チャネル状態 / 送信テスト（WeCom・Feishu） |
| `POST /api/tasks` · `POST /api/sessions/{id}/continue` | タスク dispatch / セッション続行 |
| `GET /api/sessions/{id}/terminal-ws` | 埋め込みターミナル（WebSocket + PTY、Windows） |
| `GET /api/fs/roots` · `GET /api/fs/list?path=` | サーバー側読み取り専用ディレクトリブラウズ（Web 端でのディレクトリ選択フォールバック） |
| `GET /api/fs/recent` · `POST /api/fs/recent` | 最近の作業ディレクトリ記憶（最大 8 件、`<data>/recent_cwd.json` に保存） |

`GET /healthz`、静的リソース、ログイン入口を除き、API と WS は認証が必要です：CLI/コネクタは `Authorization: Bearer <daemon token>`（WS は `?token=` も可）、ブラウザはブートストラップコードから交換した短命セッショントークンを使用します。CSV 書き出しは UTF-8 BOM 付きで、Excel でも日本語・中国語が正しく表示されます。繰り返し送信されうる操作（承認の決定、ルール/メモリの削除と編集）は `Idempotency-Key` に対応し、WS `lastSeq` リプレイとイベント重複排除と合わせて再接続をカバーします。複数のブラウザタブは `BroadcastChannel` で承認とルール変更を同期します。

<details>
<summary><b>タスクの作業ディレクトリはどう選ぶ？</b></summary>

- **PC（Electron シェル）**：「ディレクトリを選択…」でネイティブのディレクトリダイアログが開きます（`desktop/preload.js` が `contextBridge` 経由で `window.tarmac.pickDirectory()` を公開し、メインプロセスの `ipcMain.handle("tarmac:pick-directory")` が `dialog.showOpenDialog` を呼びます）。`nodeIntegration: false` と `contextIsolation: true` は変更しません。
- **Web**：ブラウザは絶対パスを取得できないため、サーバー側の読み取り専用ディレクトリブラウザへフォールバックします（ドライブショートカット → サブディレクトリ → 上位ディレクトリ →「このディレクトリを使用」）。入力欄に直接パスを打っても構いません。
- 最近のパスは入力欄の `datalist` と「最近のパス…」`<select>` の両方に表示されます。dispatch またはディレクトリ選択が成功すると `recent_cwd.json` に書き戻され、リロード後に先頭の項目が自動入力されます。

</details>

## アーキテクチャ

```text
cmd/agenthubd          daemon：HTTP+WS、短命セッション認証、OS キーリング、埋め込みコンソール、保持期間、通知
cmd/agenthub-connect   stdio↔daemon コネクタ（実際の ACP エージェントをブリッジ）
internal/acpclient     BaseAdapter（Claude Code / Codex）+ 承認ゲート + SQLite 状態
internal/server        Bridge（アダプタ登録/フレーム振り分け/WS 配信）+ Web + Feishu / WeCom + fsbrowser
internal/connector     stdio 上の JSON-RPC プロトコル層（プロセス内フェイクエージェント統合テスト付き）
cmd/agenthub-relay     公開リレー：hub が外接続で登録し、スマホはリレーエントリ経由で再接続（PRD D8、既定オフ）
internal/relay         リレー ダイヤラ（hub 側）とリレーサーバー
android/               スマホシンクライアント：QR ペアリング、エラー回復シェル、承認通知（Android アプリ）
desktop/preload.js     Electron contextBridge：ネイティブディレクトリダイアログ（PC 向け）
```

データモデル：`sessions` / `tool_calls` / `permission_requests` / `approval_history` / `approval_memory` / `notifications` / `migrations` などのテーブル。

## よくある質問

<details>
<summary><b>なぜブラウザはブートストラップコードの入力を求めるの？ トークンを直接使えばいいのでは？</b></summary>

できません。長期の daemon トークンは CLI とコネクタ専用で、ブラウザが得るのは使い捨てコードから交換した短命セッショントークンです。`sessionStorage` に保存され、リフレッシュでローテーション、ログアウトで失効、daemon 再起動で無効化されます。ページにインジェクションが発生しても、長期トークンを奪われることはありません。

</details>

<details>
<summary><b>高危険度操作を恒久許可できないのは本当？</b></summary>

本当です。高危険度ルールは「自動許可なし・恒久許可の選択肢なし」として設計されています。中危険度の操作は承認メモリに記録でき、繰り返しの確認を減らせます。メモリはエージェント種別ごとに分離され、コンソールから取り消せます。

</details>

<details>
<summary><b>機種変更やペアリング漏えいが疑われる場合は？</b></summary>

コンソールの「再バインド」でペアリングシークレットをローテーションできます。旧端末は即時に無効化され（401 rebound）、新しいスマホは新しい QR から再ペアリングします。ログイン済みのブラウザセッションや実行中のタスクには影響しません。

</details>

<details>
<summary><b>macOS / Linux では使えますか？</b></summary>

コードとしては動作するはずですが、現時点で初リリースの検証は Windows のみです。PTY 埋め込みターミナルなどの機能は現在 Windows 向けです。検証が済むまで他プラットフォームは「実験的サポート」として扱ってください。

</details>

<details>
<summary><b>データはアップロードされますか？</b></summary>

されません。daemon は既定で `127.0.0.1:8799` のみ listen し、セッション・監査・承認メモリはローカルの SQLite に保存されます。通知は、webhook / BotID を明示的に設定した場合にのみ該当メッセージが外部へ送信されます。

</details>

## 開発

```powershell
go build ./... && go vet ./... && go test ./...
node scripts/gen-openapi.mjs          # ルート変更後に /openapi.json を再生成
gradle :app:testDebugUnitTest         # android/ 内：Android 側の JVM テスト
node qa/fake-phone.mjs pair <hubUrl> <apiToken>   # 実機なしでスマホペアリング全流れをシミュレート（QA）
```

ドキュメントマップは [STATUS.md](STATUS.md)、ロードマップは [docs/roadmap.md](docs/roadmap.md)、改善トラッカーは [docs/optimization-tracker.md](docs/optimization-tracker.md)、テスト計画と自動化カバレッジは [docs/TEST_PLAN.md](docs/TEST_PLAN.md) を参照してください。

## ライセンス

MIT。詳細は [LICENSE](LICENSE)。リポジトリ全体（daemon / アダプタ / コネクタ / PTY / Web コンソール / デスクトップシェル / ドキュメント）が MIT で、商用プラグインやエンタープライズ階層はありません。サードパーティ vendored コードの著作権表示は [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)、ライセンスと商標の範囲は [docs/license.md](docs/license.md) を参照してください。
