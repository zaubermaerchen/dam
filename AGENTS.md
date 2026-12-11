# Repository Guidelines

## プロジェクト概要

`dam` は Unix パイプラインの起動ゲートです。標準入力のストリームを、解放条件（duration、datetime、signal、file と、その AND/OR の組み合わせ）が成り立つまで保持し、成り立ったら保持したデータと以後のデータを標準出力へそのまま流します。公開仕様は [dam の仕様](docs/SPEC.md) を正とします。ツール群の[共通インターフェース仕様](https://github.com/zaubermaerchen/docs/blob/main/pipeline-tools/interface-spec.md)の第1部 Core、O1（`--pidfile`、v0.6.0 で追加）、O2（`--events-fd`、`best-effort`）、O3、O4 に従います。

- 標準出力はストリームのデータ専用です。help、version、describe の出力を除き、診断やライフサイクルの記録を混ぜません。
- 入力はバイナリを含めてバイト単位で変えずに保持し、解放前に標準出力へ書きません。
- 解放前のデータは有界バッファに保持し、満杯後は通常のパイプの背圧に任せます。ディスクへの退避や無制限のバッファを導入しません。
- 一度開いたゲートは閉じません。繰り返すゲート遷移、signal と file 以外の外部解放イベント、設定可能な polling 間隔、最初から開いているモードは対象外です（`docs/SPEC.md` §1.1）。
- 下流切断（主出力の EPIPE）は 0 で終了し、SIGPIPE で死にません（共通仕様 C5、G3）。`signal.Ignore(SIGPIPE)` は使いません。
- `--pidfile` を指定した場合だけ、終了用シグナル（SIGTERM、SIGINT、SIGHUP）を捕捉し、PID ファイルを削除してから同じシグナルで終了し直します（`docs/SPEC.md` D-1）。未指定の場合は何も捕捉しません。
- 起動前検証の誤りは 2 で終了し、標準入力を読まず、標準出力に何も書きません（共通仕様 C3）。
- 依存は標準ライブラリと lapid だけにします。それ以外の外部モジュール（`golang.org/x/sys` を含む）を追加する場合は、事前にユーザーに確認します。

## 仕様と実装の関係

- 実装は `docs/SPEC.md` と共通インターフェース仕様に従います。仕様と実装が食い違う場合や、仕様が曖昧・矛盾している場合は、実装で解釈を決めずに、該当箇所と選択肢をまとめてユーザーに確認します。
- `docs/SPEC.md` の変更は、変更案を示してユーザーの承認を得てから行います。実装の都合で仕様を黙って書き換えません。共通インターフェース仕様に問題を見つけた場合は、docs リポジトリへの変更案としてユーザーに報告します。
- README、`--help`、GoDoc、診断メッセージは英語で書きます。`docs/SPEC.md` は日本語とします。

## リポジトリ構成

- `cmd/dam/main.go`: version、遅延・注入 release ゲート、stdin/stdout 転送、終了コードを担当します。
- `cmd/dam/cli_adapter.go`: `internal/cli` の validated plan を `internal/condition` の typed plan へ変換します。
- `cmd/dam/release_gate.go`: root condition の成立を runtime の CLOSED → OPEN 遷移と公開 lifecycle event へ接続します。
- `cmd/dam/events_test.go`: test-only adapter で `internal/events` の platform capability を runtime tests へ接続します。
- `cmd/dam/prestart.go`: 起動前検証の誤りの終了コード（2）への対応づけと、標準エラー出力の状態に依存しない診断の書き込み（上限つき待ち）を担当します。
- `cmd/dam/prestart_test.go` / `cmd/dam/prestart_unix_test.go`: 標準エラー出力が閉じている・満杯・書き込みがブロックする場合でも起動前検証の誤りが 2 で終了する契約を固定します。
- `cmd/dam/events_unsupported_test.go` / `internal/events/events_fd_unsupported*.go`: OpenBSD・AIX などの `--events-fd` 未対応ターゲット（起動前検証の誤り）を担当・固定します。
- `cmd/dam/pidfile_unix.go` / `cmd/dam/pidfile_other.go`: `--pidfile` の PID ファイルの作成・削除（lapid）、終了用シグナル（SIGTERM、SIGINT、SIGHUP）の捕捉と re-raise、作成と終了の同期、`pidfileSupported` を担当します。`--pidfile` 未指定時は何も購読しません。
- `cmd/dam/describe.go`: `--describe` の compact JSON schema、CLI/stream/state metadata、build-specific signal capability を担当します。
- `internal/cli/`: argv、condition syntax、AND/OR groups、buffer/events-fd validation を担当します。
- `internal/events/`: JSONL lifecycle event serialization、warn-once、descriptor duplication、OS別 transport を担当します。
- `internal/condition/`: typed condition の AND/OR composition、latch/equivalence、duration/datetime/signal/file monitoring と lifecycle を担当します。
- `cmd/dam/main_test.go`: 時刻、EOF、バイナリ保持、バックプレッシャー、解放後転送、実行時引数優先順位、I/O エラーの契約を固定します。
- `internal/cli/cli_test.go` / `internal/cli/cli_contract_test.go`: 条件構文、AND/OR、datetime/DST、buffer-size、events-fd の parser 契約を固定します。
- `internal/events/*_test.go`: JSONL serialization、warn-once、Unix FD flag / Windows pipe mode restoration を固定します。
- `internal/condition/*_test.go`: AND/OR、equivalence、timing、file probe/polling、signal lifecycle、monitor 停止を固定します。
- `cmd/dam/pidfile_test.go` / `cmd/dam/pidfile_unix_test.go` / `cmd/dam/pidfile_unsupported_test.go`: `--pidfile` の起動前検証、起動順、すべての終了経路での削除、非対応 OS での拒否、README の記述を固定します。
- `cmd/dam/pidfile_process_unix_test.go`: プロセス分離した、PID ファイルの出現を待ってから送る終了用シグナル、ブロックした標準出力、無視されていた SIGHUP、終了の契機の競合（注入点）を固定します。
- `internal/cli/pidfile_test.go`: `--pidfile` の構文、重複、空の値、絶対パスへの解決を固定します。
- `cmd/dam/main_signal_unix_test.go`: プロセス分離した実 SIGUSR1 / SIGUSR2 配線と、解放後 signal の無害化を固定します。
- `cmd/dam/main_signal_windows_test.go`: Windows で file-only を許可し、signal を含む設定を拒否する契約を固定します。
- `cmd/dam/sigpipe_unix.go` / `cmd/dam/sigpipe_other.go`: OS ごとの SIGPIPE の購読と、下流切断（stdout の EPIPE）の判定を担当します。
- `cmd/dam/main_sigpipe_unix_test.go`: プロセス分離した、下流切断と stderr 閉鎖時の終了契約を固定します。
- `.github/workflows/ci.yml`: Ubuntu、macOS、Windows で test/vet を実行し、Ubuntu で race test を実行します。
- `.github/workflows/release.yml`: Linux、macOS、Windows の amd64/arm64 と Linux armv6 向け成果物を作成します。

release workflow は `main.version` を注入してビルドし、Linux amd64 の成果物で `dam --version` の出力を確認します。

## サブエージェントの利用

軽微でないコード変更では、親エージェントは必ずサブエージェントを利用してください。

- 不明な依存関係や呼び出し経路、影響範囲を調べる必要がある実装調査は `explorer` に委譲します。
- 原因と修正方針が確定している局所的・機械的な修正、`gofmt`、明白な静的解析エラーや原因が判明しているクロスコンパイルエラーの修正、指定されたテストの実行は `fixer` に委譲します。要求が曖昧、合理的な修正方法が複数ある、または公開挙動が変わり得ると分かった場合は、変更せず親エージェントに返します。
- 原因調査、振る舞いの変更、失敗テストの追加、実装判断を伴う修正は、担当ファイル、完了条件、検証方法を明示して `coder` に委譲します。
- 実質的な振る舞いの変更や、並行処理、互換性、セキュリティなどにリスクがある実装後は、`reviewer` に回帰、境界条件、互換性、セキュリティ、テスト不足を確認させます。
- 親エージェントが重要な設計判断に迷い、既存資料と調査でも解決できない場合は、読み取り専用の `advisor` に論点を絞って相談できます。`advisor` は実装せず、親エージェントが判断案をまとめてユーザーに確認します。
- 独立した作業は並列化し、担当範囲を重複させません。共有ワークツリー上の他者の変更を取り消してはいけません。
- 親エージェントは委譲前に Issue 本文、作業ツリー、公開仕様上の承認点だけを確認します。関連 Issue、履歴、呼び出し経路、影響範囲の詳細調査は `explorer` に任せ、同じ調査を繰り返しません。
- `coder` は TDD の red / green について、完全な実行コマンド、対象テスト名、red の意図した失敗理由、green の結果を報告します。
- 軽微な文言修正や単純な一行変更では、委譲は必須ではありません。

サブエージェントは報告に、根拠となるファイルと行、変更内容、実行したコマンドと結果を含めてください。親エージェントは同じ調査や実装を最初から繰り返さず、報告と差分を確認し、不足する箇所だけ追加調査します。

要求の解釈、公開 CLI 契約、並行処理モデル、OS 間互換性、データ形式、セキュリティ、変更間の競合に関する判断は親エージェントが担当します。重要な判断は案と理由をまとめ、実装前に毎回ユーザーに確認してください。Issue や依頼に明記されていない振る舞いの変更も、実装前にユーザーに確認してください。局所検証は担当サブエージェントに任せ、親エージェントは統合後に変更内容に応じた全体検証を実行してから完了を報告してください。

## 開発プロセス

### テスト駆動開発

振る舞いを追加・変更する場合や不具合を修正する場合は、原則としてテスト駆動開発で進めます。

1. 期待する振る舞いを示す失敗テストを先に追加します。
2. テストを通す最小限の実装を行います。
3. テストを維持したまま、重複や分かりにくさを整理します。

既存テストで契約が十分に固定されているリファクタリングでは、変更前後に該当テストを実行します。コメントや文書だけの変更では、新しいテストの追加は必須ではありません。

### コミット

- 一つの機能、一つの修正、または同じ論点のレビュー指摘群を、一つの論理コミットにまとめます。
- 実装と、その振る舞いを保証するテストは同じコミットに含めます。
- 無関係な変更を同じコミットへ混ぜません。
- レビュー対応は、元の実装と区別できる独立したコミットにします。

### コードコメント

- 各 Go ファイルの先頭付近に、そのファイルが担当する責務を短く記載します。
- ビルドタグは必ずファイルの先頭に置き、責務コメントは `package` 宣言後に置きます。パッケージ全体の説明は package comment として記載します。
- 複雑な制御、並行処理、OS 固有処理、終了コードなどには、「何をしているか」ではなく「なぜ必要か」を説明します。
- コードをそのまま言い換えるコメントや、実装より強い保証を示すコメントは避けます。

## 検証

変更内容に該当する検証を実施します。PR では必要な全体検証と CI の結果も確認します。

- `gofmt` と `git diff --check`
- `go test ./...`
- 並行処理に関係する変更では `go test -race ./...`
- `go vet ./...`
- OS 固有コードに関係する変更では、対象 OS のテストまたはクロスコンパイル
- PR の GitHub Actions が Ubuntu、macOS、Windows、race の各ジョブで成功すること

## エージェントの設定ファイル

- サブエージェントは、Codex 用を `.codex/agents/`、Claude Code 用を `.claude/agents/` に置きます。同じ名前のサブエージェントは同じ役割と指示を持つように保ちます。
- スキルは、Codex 用を `.agents/skills/`、Claude Code 用を `.claude/skills/` に置き、内容を同一に保ちます。片方を変更したら、もう片方も同じコミットで変更します。

## PR レビュー対応

- 指摘が現在の差分にも該当するか確認してから修正します。
- 対応コミットを push した後、変更内容とコミットをレビューコメントへ返信します。
- 対応テストと CI の成功を確認してから、該当するレビュースレッドだけを解決します。
