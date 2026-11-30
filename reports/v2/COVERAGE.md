# reports/v2 · 证据登记索引

> 本文件**只是索引，不承载任何登记**：登记按会话拆分到 `reports/v2/COVERAGE.d/*.md`，
> 一个会话一个文件，谁登记谁写自己的那份 —— 共享文件被并行会话反复卷进别人提交的病根就在这里。
>
> - 新登记：在 `COVERAGE.d/` 下新建以自己任务/会话命名的 md（如 `w1-00-evidence-gate.md`），
>   在里面写 `## [R]/[Q] 登记项` 与/或 `## [T] 存量证据目录` 小节；
> - 一个 E-ID 只许出现在一个文件里，出现两次即红（R-F）；
> - 只许登记设计 §3 验收矩阵里有的编号，自造或拼错即红（R-G）；
> - 无产物也要留证：小节里写 `none` + 紧跟着一行 `理由：…`；
> - 门禁：`go test ./internal/repoguard -run TestV2Evidence -v`（规则见 `internal/repoguard/v2_evidence_test.go` 文件头）。
