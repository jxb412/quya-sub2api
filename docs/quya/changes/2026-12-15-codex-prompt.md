# 2026-12-15  Codex 内置提示词

Q08，基线 `2d87b8187`，发布版本 `0.4.38-quya.1`。

部分默认模板会让 Codex 自称 GPT-5。将 `backend/internal/pkg/openai/instructions.txt`、`instructions_gpt5_{1,2,5,6}.txt` 和 `deploy/codex-instructions.md.tmpl` 的自述改成 GPT-6。沿用这些模板的旧型号也会看到新称呼。模型 ID、实际选模、定价及客户自带指令保持原样。

`backend/internal/service/openai_codex_models_service.go` 对 Astra 清单继续识别旧版完整默认模板，含自定义后缀的内容仍按用户指令保留。无数据库变更和新增配置。

回归入口为 `backend/internal/pkg/openai/instructions_test.go`、`backend/internal/service/openai_codex_transform{,_additions}_test.go`、`openai_gpt63_test.go`，同时核对非 GPT 身份剥离、零新增提示词和稳定缓存前缀。

## 发布验收

[应用提交](https://github.com/jxb412/quya-sub2api/commit/e5e114df5bfbf0aeed16fbbf6e7e209192c74213)的本地回归、[CI](https://github.com/jxb412/quya-sub2api/actions/runs/49357881502)、[安全扫描](https://github.com/jxb412/quya-sub2api/actions/runs/49357881590)和[镜像构建](https://github.com/jxb412/quya-sub2api/actions/runs/49357909644)通过。三个正式节点均核验为 `0.4.38-quya.1-ctxpool.e5e114df5bfb`，镜像摘要为 `sha256:469cd9dba0985775be519449a0d765efc21696aa02a6fa3c979b21300028402b`。

三个运行中的程序均检出五份新模板前缀。WS V2 路由仍开启，容器健康且重启计数为零。最后一台切换期间本机健康检查中断 10.62 秒，两个公网入口分别有 6 次和 7 次探测失败，之后各连续通过 33 次。探测失败次数无法换算为实际客户失败请求数。
