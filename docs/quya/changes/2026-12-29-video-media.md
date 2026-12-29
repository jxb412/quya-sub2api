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

上传支持 MP4 及 JPEG、PNG、WebP。单视频 32 MiB，单会员暂存共 64 MiB、默认 15 分钟。每请求最多 16 张参考图，图片像素不超过 4096²；请求含转成 Base64 后的图片合计不超过 4 MiB。较大图片建议缩小或用 URL。

- backend/internal/pkg/openaivideo：files 和 reference_images 校验文件实际类型、持有租约；turn 与 multimodal 对不同文件顺序编号，校验客户端原图和各轮抽帧，重复 ID 不重复上传。OAuth 每段必须读到帧；共用 4 次读、5 轮推理、16 MiB 抽帧预算。
- handler/openai_video_files、openai_gateway_handler：审核与在途预留使用展开后的请求，原图沿用已有图片审核，抽帧仍走专用审核。service/setting_video_read_policy、video_read_limits 与前端 VideoReadPolicyEditor 管理数量和限额。
- service/codex_video_read_apikey_relay、openai_video_api_fallback：上游需自身支持所用请求格式。多视频须按 file_id 逐个证明已读取，再还原本地编号。已上传后不换号重发。保持现有分组视频倍率、多轮用量聚合和单次结算。
- 验证：openaivideo 全包、服务/API 中继、路由、handler、admin、repository 视频相关测试；前端设置、用户选择与翻译测试、类型检查、ESLint、构建及产物检查。模拟上游结果不代表任意外部 API 渠道均支持多视频。
