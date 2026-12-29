# Q28 · 0.4.65 多视频、参考图与会员限额

基线 8d23ee070。旧桥接只允许单视频加文字。现在同一非流式 HTTP POST /v1/responses 可混合以下内容；仍只声明一个 server video_read 工具。上传和分析使用同一节点、同一会员和同一把 Key。以下 file_id 仅为示例，分别用 POST /v1/files、purpose=user_data 上传并替换。图片也可用 image_url 字符串（HTTP(S) 或 data:image/...;base64,...），与 file_id 二选一。

```json
{
  "model": "gpt-6.3-astra",
  "stream": false,
  "tools": [{"type":"video_read","execution":"server"}],
  "input": [{"role":"user","content":[
    {"type":"input_text","text":"对照产品图，比较参考片与操作视频，写一份演示脚本。"},
    {"type":"input_image","file_id":"file-product"},
    {"type":"input_video_reference","execution":"server","file_id":"file-reference"},
    {"type":"input_video_reference","execution":"server","file_id":"file-demo"}
  ]}]
}
```

网关设置 → 视频识别：max_videos 默认 3，可调 1–3。user_limits 按 user_id 单独覆盖 concurrency 和 rpm（各 1–1000），所有 Key 和节点共享，不授予额外权限。旧端不传保留，空数组清除。沿用 settings.video_read_policy 和共享 Redis，不新增迁移。旧版回退前保留该策略快照，旧版不识别新字段。

上传支持 MP4 及 JPEG、PNG、WebP。单视频 32 MiB，单会员在每个节点暂存共 64 MiB、默认 15 分钟。单个图片文件不超过 3 MiB 减 1 KiB。每请求最多 16 张参考图，上传或内嵌的图片像素不超过 4096²；整个请求的 JSON 在图片转成 Base64 前后均不得超过 4 MiB。较大图片建议缩小或用 URL。

接入时保持 `stream:false`，图片与视频放在 `role:user` 的 `content` 里。每个文件单独以 `multipart/form-data` 上传，字段为 `file` 和 `purpose=user_data`。上传返回 `processed` 表示暂存成功。多视频分析返回后，按 `output` 里已完成的 `video_read_call.file_id` 与上传的 ID 对照，不要假定读取顺序与提交顺序相同。结束后可以用原 Key 在原节点 `DELETE /v1/files/{file_id}` 释放暂存空间。

在「网关设置 → 视频识别 → 指定会员单独限额」按邮箱或 ID 添加会员。每个分析请求只占用一次会员额度；实际计费用量仍是多轮汇总，不等于一轮的消耗。调高会员限额不改变上游承载能力或分组费率。

| HTTP 429 消息 | 含义 | 处理 |
| --- | --- | --- |
| `video analysis rate limit exceeded` | 会员最近 60 秒内获准的分析次数已到上限 | 降低提交频率，等待窗口释放 |
| `member video analysis concurrency limit reached` | 同一会员的在途分析已满 | 按会员排队，等前一笔结束 |
| `account video analysis concurrency limit reached` | 上游 OAuth 账号的视频并发已满 | 等待账号空位，单独放宽会员限额不能解决 |

## 实现与验证

- backend/internal/pkg/openaivideo：files 和 reference_images 校验文件实际类型、持有租约；turn 与 multimodal 对不同文件顺序编号，校验客户端原图和各轮抽帧，重复 ID 不重复上传。OAuth 每段必须读到帧；共用 4 次读、5 轮推理、16 MiB 抽帧预算。
- handler/openai_video_files、openai_gateway_handler：审核与在途预留使用展开后的请求，原图沿用已有图片审核，抽帧仍走专用审核。service/setting_video_read_policy、video_read_limits 与前端 VideoReadPolicyEditor 管理数量和限额。
- service/codex_video_read_apikey_relay、openai_video_api_fallback：上游需自身支持所用请求格式。多视频须按 file_id 逐个证明已读取，再还原本地编号。已上传后不换号重发。保持现有分组视频倍率、多轮用量聚合和单次结算。
- 验证：openaivideo 全包、服务/API 中继、路由、handler、admin、repository 视频相关测试；前端设置、用户选择与翻译测试、类型检查、ESLint、构建及产物检查。模拟上游结果不代表任意外部 API 渠道均支持多视频。

## 交付

- 功能提交 `357f0b9dcd1b`，镜像对应 `10e64d8d95ea4ff9a9ad1ff76d16260d79303860`，版本 `0.4.65-quya.1-ctxpool.10e64d8d95ea`。[构建记录](https://github.com/jxb412/quya-sub2api/actions/runs/52503650668)；Linux amd64 镜像 `ghcr.io/jxb412/sub2api@sha256:f79db0dd0fc5cd0cf79225e97ea0d5a3dfea39e0cdd8fc676b3cd604d5e08fde`。
- 测试提交 `bc04d5398b9f` 仅更新 `backend/internal/server/api_contract_test.go` 两处后台设置 JSON 预期，应用代码与镜像一致。[CI](https://github.com/jxb412/quya-sub2api/actions/runs/52505228783) 单元测试、集成测试、静态检查和前端检查均通过，[安全扫描](https://github.com/jxb412/quya-sub2api/actions/runs/52505228758)通过。
- 本地用模拟 OAuth 上游按 2、3、1 的顺序读取三段不同 MP4，并同传一张 PNG。确认上传顺序、抽帧归属、返回的本地文件 ID 和单次限额；4 轮用量合计 275 个模拟 token，只扣一次模拟余额。未向真实上游发起计费请求。
- 测试服从 0.4.64 升级后健康、0 重启，316 条迁移记录不变。隔离容器使用独立数据库和 Redis，实测上传三段 MP4 样本及 JPEG、PNG、WebP，验证混传解析、不同 Key 隔离、删除、1–3 段限制、15 组非法配置、旧版写入和会员限额触发的两类 429。TEAM、GPT 用量、Luna、Zstd、巡检和余额提醒回归通过，临时资源已清理。
- 三台正式服预拉同一摘要，逐台核对旧镜像可用；预拉前后仍运行 0.4.64，配置、限额、分组倍率、主备各 324 条迁移记录未变。

## 正式部署

三台正式服已从 0.4.64 逐台切换到上述 0.4.65 镜像。逐台验证应用版本、节点标识、WS、健康状态和回滚备份，重启计数均为 0，两个公网入口均返回新版本且健康。单节点本地健康探测中断约 15–27 秒，不代表全站中断时长。视频识别策略、分组倍率、巡检与余额提醒配置保持原值，主备数据库迁移记录各 324 条不变。正式验收未调用收费上游。
