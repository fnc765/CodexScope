# CodexScope

CodexScopeは、ローカルに保存されたCodexのrollout JSONLを解析し、通常スレッド、Guardian Auto-review、その他のサブエージェントに分けてトークン使用量を可視化するWindows向けローカルアプリです。

<p align="center">
  <img src="docs/screenshots/01-dashboard-overview.png" alt="CodexScopeのダッシュボード。トークン使用量、Auto-review比率、日別推移を表示" width="100%">
</p>

画面の詳しい読み方と操作方法は、**[日本語利用ガイド](docs/USAGE_JA.md)** を参照してください。

## 主な機能

- `sessions/**/rollout-*.jsonl` をストリーミング解析
- 通常スレッド、Guardian Auto-review、その他Subagentを分離
- 累積トークンカウンターを差分化し、セッション別・日別に集計
- `parent_thread_id` によるAuto-review使用量の親スレッド帰属
- Guardian審査と繰り返しコマンド系列の集約
- 読み取り、テスト、ビルド、変更、ネットワーク、破壊的操作などの分類
- Context compactionと解析状態の診断
- JSON、Excel互換CSV、印刷・PDF出力
- 公開用匿名化モード
- SQLite / WALの読み取り専用ヘッダー診断

## 対応環境

| 項目 | 内容 |
|---|---|
| 配布バイナリ | Windows 10 / 11、x64 |
| インストール | 不要。単一EXEで起動 |
| 管理者権限 | 不要 |
| 実行時依存 | Python、Node.js、Goは不要 |
| ブラウザー | Windowsの既定ブラウザー |
| 既定の解析先 | `CODEX_HOME`、未設定時は `%USERPROFILE%\.codex` |

配布EXEはコード署名されていません。Windows SmartScreenが表示された場合は、リリースに含まれる `SHA256SUMS.txt` とファイルのSHA-256を照合してください。

## すぐに使う

1. `CodexScope-v1.0.1-windows-x64.exe` を任意のフォルダーへ保存します。
2. EXEをダブルクリックします。
3. 既定のブラウザーでローカルダッシュボードが開きます。
4. 期間と「アーカイブを含む」を設定します。
5. 終了時は画面右上の「終了」を押します。

ブラウザーのタブを閉じるだけでは、バックグラウンドのCodexScopeプロセスが残る場合があります。通常は画面内の「終了」を使用してください。

## プライバシーと安全性

CodexScopeは次の制約で動作します。

- HTTPサーバーは既定で `127.0.0.1` の空きポートだけを使用します。
- 起動ごとにランダムなローカルアクセストークンを生成します。
- HTML、CSS、JavaScriptはEXE内に埋め込まれ、外部CDNや分析APIを使用しません。
- rollout JSONL、SQLite、WALは読み取り専用で扱います。
- プロンプト本文、コマンド引数、URLをレポートへ出力しません。
- 公開用匿名化では、ユーザー名、絶対パス、プロジェクト名、スレッド名、完全なセッションIDなどを伏せます。
- 「許可候補」等の判定は提案のみで、Codexの承認設定を自動変更しません。

ブラウザー拡張機能は表示中のページへアクセスできる場合があります。機密性が高い環境では、拡張機能を無効化したブラウザープロファイルを使用してください。

## コンソール版

診断や自動処理には、リリースZIP内の `CodexScope-v1.0.1-windows-x64-console.exe` を使用できます。

```powershell
.\CodexScope-v1.0.1-windows-x64-console.exe `
  --codex-home "$env:USERPROFILE\.codex" `
  --days 30 `
  --include-archived `
  --redact `
  --export-json .\codexscope-report.json `
  --export-csv .\codexscope-sessions.csv
```

主なオプションは以下です。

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

## 集計上の注意

- `token_count` の累積値を時系列で差分化します。カウンターが減少した場合はリセット後の区間として加算します。
- `cached_input_tokens` は `input_tokens` の内数であり、合計へ重ねて加算しません。
- Auto-reviewスレッドに `parent_thread_id` がある場合、そのトークンを親スレッドのReviewトークンへ帰属します。
- `token_count` がないセッションの推定下限は、報告済みトークン合計へ混ぜません。
- コマンド分類は文字列ベースのヒューリスティックであり、実際の副作用を保証しません。
- 金額、残クレジット、レート制限は計算しません。
- rollout JSONLは外部向けの固定スキーマではないため、Codex側の形式変更後に更新が必要になる場合があります。

## ソースからビルド

必要要件はGo 1.23以降です。外部Goモジュールは使用していません。

Windows PowerShell:

```powershell
.\build.ps1
```

LinuxまたはmacOSからWindows向けにクロスビルド:

```bash
./build.sh
```

テストのみ実行する場合:

```bash
go test -count=1 ./...
go test -race ./...
go vet ./...
```

## Gitリポジトリ

このソースはGitで管理されています。

- `main`: 安定版の履歴
- `v1.0.0`: 初回実装
- `v1.0.1`: README、日本語利用ガイド、操作別スクリーンショットを追加した文書リリース

配布されているGit bundleから復元する場合:

```bash
git clone CodexScope-v1.0.1-git.bundle CodexScope
cd CodexScope
git log --oneline --decorate --graph --all
```

通常の開発では、変更ごとに作業ブランチを作成し、テスト成功後に `main` へ統合してください。

```bash
git switch -c feature/example
go test ./...
git add -A
git commit -m "feat: describe the change"
git switch main
git merge --ff-only feature/example
```

## ドキュメント

- [日本語利用ガイド](docs/USAGE_JA.md)
- [実装計画](IMPLEMENTATION_PLAN.md)
- [テストレポート](TEST-REPORT.txt)
- [変更履歴](CHANGELOG.md)
- [ライセンス](LICENSE)

## スクリーンショットについて

READMEと利用ガイドの画像は、リポジトリに含まれる合成デモデータを解析し、公開用匿名化を有効にして取得しています。実ユーザーのCodex履歴、パス、プロンプト、秘密情報は含まれません。

再生成手順は `scripts/capture_screenshots.py` の先頭コメントを参照してください。

## ライセンス

MIT License。詳細は [LICENSE](LICENSE) を参照してください。
