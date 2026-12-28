# Q32：在账号列表显示降智原因

2026-12-28，Quya 0.4.58-quya.1，基于 [知识库日期 xhigh](2026-12-28-knowledge-date-effort.md) 提交 `b380c41d5bbd`。原标签只能悬停查看详情，组合检查仅看原因代码还会漏掉其他失败项。

[账号状态](../../../frontend/src/components/account/AccountStatusIndicator.vue)在“疑似降智”下按行展示标记中已有的全部失败说明。悬停可见原检测分组、时间及自动暂停提示，避免将转组后的当前分组当成来源。沿用 OpenAI OAuth 和已确认降智的显示条件；没有说明时回退到原因码或未记录提示。不查询额外接口。

[知识库判定](../../../backend/internal/service/group_degrade_answer.go)只把匹配到的固定年份写入原有说明，不存回答原文。旧记录只能确定包含 2024 或 2025，不补写历史数据。不改投票规则、调度、分组配置或数据库结构。

初版 `48cfc6d4b7ed` 后补充了窄屏独立换行和已知历史原因码的中英文提示。本地验证：[后端](../../../backend/internal/service/group_degrade_answer_test.go)及仓库层 TestGroupDegrade 通过；[账号组件](../../../frontend/src/components/account/__tests__/AccountStatusIndicator.spec.ts)、分组组件和语言包共 47 项通过，覆盖转组、多项失败、历史标记和恢复；类型检查和 ESLint 通过。
