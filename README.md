# CodexScope

CodexScopeは、ローカルに保存されたCodexのrollout JSONLを読み取り、通常スレッド、Guardian Auto-review、その他のサブエージェントに分けてトークン使用量を可視化するWindows向けローカルアプリです。

## ダウンロード版の使い方

1. `CodexScope-v1.0.0-windows-x64.exe` を任意のフォルダーへ保存します。
2. EXEをダブルクリックします。
3. 既定のブラウザーでローカルダッシュボードが開きます。
4. 終了時は画面右上の「終了」を押します。

インストール、管理者権限、Python、Node.jsは不要です。既定では環境変数 `CODEX_HOME`、未設定なら `%USERPROFILE%\.codex` を参照します。

> この配布物はコード署名されていません。Windows SmartScreenが警告した場合は、ファイルのSHA-256を本リリースの `SHA256SUMS.txt` と照合してから実行してください。

## 主な機能

- `sessions/**/rollout-*.jsonl` のストリーミング解析
- 通常スレッド、Auto-review、その他Subagentの分離
- `token_count.info.total_token_usage` の累積カウンターを差分化
- Auto-review子スレッドを `parent_thread_id` で親スレッドへ帰属
- 日別推移、セッション別使用量、Auto-review比率の表示
- Guardian審査結果と繰り返しコマンド系列の集約
- 読み取り、テスト、ビルド、変更、ネットワーク、破壊的操作などのヒューリスティック分類
- context compaction回数の集計
- JSON / CSVエクスポート、印刷・PDF保存
- 公開用匿名化モード
- SQLite / WALの読み取り専用ヘッダー診断

## プライバシーと安全性

CodexScopeは既定で次の制約を持ちます。

- HTTPサーバーは `127.0.0.1` の空きポートだけで待ち受けます。
- 起動ごとにランダムな48桁のローカルアクセストークンを生成します。
- HTML、CSS、JavaScriptはEXE内に埋め込まれ、CDNや外部APIへ接続しません。
- CodexのJSONL、SQLite、WALは読み取り専用で開きます。
- プロンプト本文、コマンド引数、URLはレポートへ出力しません。
- 公開用匿名化モードでは、ユーザー名、絶対パス、プロジェクト名、スレッド名、完全なセッションID、独自コマンド名、非標準npmスクリプト名を伏せます。
- 「許可候補」等の判定は提案のみです。Codexの承認設定を自動変更しません。

ローカルデータを外部へ送信するコードは含まれていません。ただし、ブラウザー拡張機能はページ内容へアクセスできる場合があります。機密性が高い環境では拡張機能を無効化したブラウザープロファイルを使用してください。

## 集計定義

### 報告済みトークン

各セッションの `token_count` に保存された累積値を時系列で差分化します。カウンターが減少した場合は新しい区間として扱い、リセット後の値を加算します。

`cached_input_tokens` は `input_tokens` の内数として表示し、`total_tokens` に重ねて加算しません。

### Auto-review

次のいずれかを含むセッションをAuto-reviewとして分類します。

- `thread_source = subagent` と `source.subagent.other = guardian`
- `subagent_guardian` マーカー
- `model = codex-auto-review`

Auto-reviewセッションに `parent_thread_id` がある場合、その使用量を親スレッドの「Reviewトークン」へ帰属します。価格換算は行いません。`codex-auto-review` が請求上どのモデルに対応するかを推測しないためです。

### token_countがないセッション

保存済みtranscriptの文字量から保守的な推定下限を計算しますが、報告済みトークン合計には混ぜません。ダッシュボードでは計測カバレッジと推定下限を別表示します。

### Guardian審査

同じGuardian審査IDの進行中・完了イベントは1件へ統合します。コマンドは実行ファイルと安全なサブコマンド系列だけを保持し、引数、パス、URLを破棄します。

### Compaction

`compacted` と `context_compacted` がほぼ同時に記録される場合があるため、2秒以内の重複を1回として集計します。

## 画面操作

- **期間**: 7日、30日、90日、全期間
- **アーカイブを含む**: `archived_sessions` をレポートへ含めます
- **公開用匿名化**: 表示・エクスポートを匿名化します。既定で有効です
- **再解析**: 実行中に増えたJSONLを読み直します
- **JSON / CSV**: 現在のフィルター条件で保存します
- **印刷 / PDF**: ブラウザーの印刷機能を開きます
- **終了**: ローカルHTTPサーバーを停止します

## コンソール版

リリースZIPには診断・自動処理向けの `CodexScope-v1.0.0-windows-x64-console.exe` も含まれます。

```powershell
.\CodexScope-v1.0.0-windows-x64-console.exe `
  --codex-home "$env:USERPROFILE\.codex" `
  --days 30 `
  --include-archived `
  --redact `
  --export-json .\codexscope-report.json `
  --export-csv .\codexscope-sessions.csv
```

主なオプション:

```text
--codex-home PATH       Codexデータディレクトリ
--days N                集計日数。0は全期間
--include-archived      アーカイブ済みセッションを含める
--redact                エクスポートを匿名化
--export-json PATH      JSONを書き出して終了
--export-csv PATH       CSVを書き出して終了
--no-browser            ブラウザーを自動起動しない
--listen ADDRESS        待受アドレス。既定は127.0.0.1
--port PORT             待受ポート。0は自動選択
--version               バージョン表示
```

外部公開アドレスでの待ち受けは想定していません。`--listen` は原則として `127.0.0.1` のまま使用してください。

## 制約

- rollout JSONLは外部向けの固定スキーマではありません。Codex側の形式変更後はパーサー更新が必要になる場合があります。
- 古いセッションや一部クライアントではAuto-reviewメタデータまたは `token_count` が存在しない場合があります。
- 書き込み途中の末尾JSON行は破損扱いにせず無視します。「再解析」で完成後の行を取得できます。
- コマンド分類は文字列ベースのヒューリスティックです。実際の副作用を保証するものではありません。
- 金額、残クレジット、レート制限は計算しません。
- 本ビルドはWindows x64向け、未署名です。Windows実機上でのコード署名・インストーラー検証は行っていません。

## ソースからのビルド

必要要件はGo 1.23以降だけです。外部Goモジュールは使用していません。

Windows PowerShell:

```powershell
.\build.ps1
```

Linux/macOSからWindows向けにクロスビルド:

```bash
./build.sh
```

個別実行:

```bash
go test ./...
go test -race ./...
go vet ./...
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath \
  -ldflags="-s -w -buildid= -H=windowsgui -X main.version=1.0.0" \
  -o dist/CodexScope-v1.0.0-windows-x64.exe .
```

## テスト範囲

- 累積カウンター差分とリセット
- Auto-review分類と親スレッド帰属
- Guardian審査の重複統合
- Compaction重複排除
- 期間・アーカイブフィルター
- 末尾不完全行と巨大行の処理
- コマンド正規化、リスク分類、公開用匿名化
- JSON / CSV出力
- ローカルAPI認証、HTTPメソッド制約、セキュリティヘッダー
- デモrollout一式によるE2E集計
- Race detector、`go vet`、Windowsクロスビルド
- 同一ソースのLinuxビルドを使ったHTTP API・終了処理・ブラウザーDOM描画検証

詳細は `TEST-REPORT.txt` を参照してください。

## 設計上参照した資料

- OpenAI Codex Advanced Configuration: local history persistence under `CODEX_HOME`
- OpenAI Codex App Server: persisted thread logs are JSONL files and archived sessions are stored separately
- `openai/codex` rollout recorder tests: `guardian_assessment` event compatibility
- `openai/codex` issue examples: current Guardian child metadata and `token_count.total_token_usage` shapes

これらは実装時点の形式を確認するための資料です。GitHub issueの例は安定したAPI仕様ではありません。

## ライセンス

MIT License。詳細は `LICENSE` を参照してください。
