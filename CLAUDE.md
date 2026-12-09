# Claude Code 向けの指示

このリポジトリの方針は `AGENTS.md` にまとめています。他のコーディングエージェントと同じ内容を使うため、ここでは取り込むだけにします。

@AGENTS.md

## Claude Code での補足

- `AGENTS.md` の「サブエージェントの利用」に出てくる `explorer`、`coder`、`fixer`、`reviewer`、`advisor` は、`.claude/agents/` に定義したプロジェクトのサブエージェントです。Claude Code 組み込みの汎用エージェントではなく、これらを使います。
- コミット前・PR 前の検証には `.claude/skills/go-change-verifier` を、Issue から実装・ドラフト PR・レビュー対応までを進めるときは `.claude/skills/issue-delivery` を使います。
- `issue-delivery` は外部のスキル `grilling`、`domain-modeling`、`ponytail` を前提にしています。使えない場合は、スキルの指示どおり作業を止めてユーザーに知らせます。
