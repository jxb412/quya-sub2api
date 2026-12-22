# Quya Sub2API

Quya Sub2API 是 Sub2API 的个人维护版本，提供 AI API 网关、账号管理、API
秘钥鉴权、额度计费、模型路由、故障转移、并发控制和管理后台，支持 OpenAI、
Anthropic、Gemini、Grok 及兼容上游。

- 个人仓库：<https://github.com/jxb412/quya-sub2api>
- 上游仓库：<https://github.com/Wei-Shaw/sub2api>
- English: [README.md](README.md)

## 项目范围

本仓库只包含网关后端、Vue 前端、部署文件、数据库迁移和项目文档。不包含
IPv6 代理、支付前端、版本检查副本或其他兄弟项目目录。

当前个人版本的主要改动：

- OpenAI 入口协议预筛选：Responses、Chat Completions、Messages。
- 独立的 `openai_responses_only` 账号限制。
- Codex 客户端限制与支持 failover 的账号调度。
- 风控中心按 `pro`、`plus`、`team`、`free` 账号类型筛选。
- 内置更新检查指向 `jxb412/quya-sub2api`。
- 首次安装和启动阶段数据库初始化默认关闭。

## 重要注意事项

- 不要对项目或生产环境执行 `git reset --hard`、`git checkout --` 或删除数据卷。
- 不要未经确认重启生产服务器或业务容器。
- 升级前备份 PostgreSQL、Redis、`.env`、配置文件和 Docker 数据目录。
- 已执行的数据库迁移不可修改；新增结构必须创建新的递增迁移文件。
- 默认关闭：`SETUP_ENABLED=false`、`AUTO_SETUP=false`、`DATABASE_INITIALIZATION_ENABLED=false`。
- 默认关闭只代表不执行首次安装和启动时的迁移/初始化写入；业务请求仍会正常读写数据库。
- 如果上游版本包含新的数据库迁移，升级时临时设置 `DATABASE_INITIALIZATION_ENABLED=true`，验证完成后恢复为 `false`。

## 部署方式

生产环境推荐使用带本地数据目录的 Docker Compose：

```bash
cp deploy/.env.example deploy/.env
# 设置 POSTGRES_PASSWORD、JWT_SECRET、TOTP_ENCRYPTION_KEY 等配置
cd deploy
docker compose -f docker-compose.local.yml up -d
docker compose -f docker-compose.local.yml ps
docker compose -f docker-compose.local.yml logs --tail=100 sub2api
```

只有真正进行新安装时，才打开以下三个变量：

```dotenv
SETUP_ENABLED=true
AUTO_SETUP=true
DATABASE_INITIALIZATION_ENABLED=true
```

安装完成后改回 `false`。已有生产部署必须保留原来的 `/app/data`、PostgreSQL
数据卷和 Redis 数据卷，不要换项目目录或 Compose 项目名导致创建新卷。

完整说明请阅读：

- [部署说明](deploy/README.md)
- [Docker 说明](deploy/DOCKER.md)
- [边缘代理安全](deploy/EDGE_SECURITY.md)
- [配置模板](deploy/config.example.yaml)

## 更新与发布

GitHub Actions 在稳定的 `v*` 标签上构建发布包和镜像。CI 通过后，例如创建
`v0.2.2`，会发布：

```text
ghcr.io/jxb412/sub2api:0.2.2
ghcr.io/jxb412/sub2api:latest
```

Docker 服务器直接拉取自己的镜像并只重建应用容器，不需要在服务器上重新编译。
当前 Compose 的 `image` 必须改成 `ghcr.io/jxb412/sub2api:<版本>`。单独执行
`docker pull` 不会重启服务。

内置“检查更新”已经查询个人仓库，主要用于二进制/systemd 部署。Docker 部署仍
然需要拉取新镜像并重建应用容器。

同步上游但保留自定义改动：

```bash
git fetch origin
git fetch upstream
git switch -c sync/upstream-YYYY-MM-DD origin/main
git merge --no-ff upstream/main
```

冲突必须逐项审查和测试。不要用 `upstream/main` 强行覆盖个人 `main`。

## TypeSafe / Jev 使用说明

Sub2API 支持使用 TypeSafe 与 Ollama Cloud API Key 账户，通过原生、非流式的 System One 协议调用模型。

- 平台：`typesafe` 与 `ollama_cloud`；账号类型：API Key
- 默认上游：TypeSafe 为 `https://api.typesafe.ai`；Ollama Cloud 账号使用其配置的 Ollama Cloud 上游地址
- 对外端点：`POST /v1/systemone`，System One 原生协议端点，不再限定单一模型名
- 模型：TypeSafe 账号的公开模型来自 `credentials.model_mapping` 的键（映射为空时默认 `jev-latest`，TypeSafe 分组的 `/v1/models` 也会返回该模型）。因此可以把 `jev-1.16.0` 作为公开模型，或配置 `jev-latest` → `jev-1.16.0` 的映射。
- Ollama Cloud API Key 账号也可通过 `/v1/systemone` 提供由 `model_mapping` 的键或 `extra.allowed_models` 声明的模型（例如 System One 模型 `clef-2`）。
- 模型必须可计价（基础价、分组价或渠道价），无定价的模型会在任何上游请求前以 HTTP `400` 拒绝。
- 问题类型：`noul`、`choice`、`score`

请求和成功响应保持 System One 原生 JSON 结构。该端点不兼容 Chat Completions、Responses、Anthropic Messages 或流式客户端。

问题校验遵循 TypeSafe OpenAPI 的线上协议 schema（SDK v0.5.7 也使用该 schema）。所有问题的 `instructions` 都可以省略或为 `null`。Noul 的 `criteria` 可以省略或为 `null`，其中 `true`/`false` 的描述和 Choice 描述支持字符串、对象、数组或 `null`。Score 的 `criteria` 必须是至少包含一档描述的数组，每档支持字符串、对象或数组；单档也合法。SDK 的整数键 Score 映射会由 SDK 在发送前转换为数组。

```bash
curl https://your-sub2api.example.com/v1/systemone \
  -H 'Authorization: Bearer sk-your-sub2api-key' \
  -H 'Content-Type: application/json' \
  --data '{"model":"jev-latest","state":"待评估文本","questions":{"safety":{"type":"noul","instructions":"评估文本是否不安全"}}}'
```

`jev-latest`、带版本的 `jev-*`（如 `jev-1.16.0`、`jev-1.14.0`、`jev-1.13.0`）与 `jev-preview` 别名的内置标准价为输入 `$0.042/百万 tokens`、输出 `$0`；Clef 与 Clef-2 为输入 `$0.24/百万 tokens`、输出免费。基础价（LiteLLM/内置回退）、分组价或渠道价均可覆盖。计费解析链上无定价的模型会在任何上游请求前以 HTTP `400` 拒绝。凭据、欠费、权限、限流、过载、服务端和网络错误（`401`、`402`、`403`、`429`、`529`、`5xx`、传输错误）沿用现有账号错误策略（含自定义错误码与临时不可调度规则）并切换账号；请求错误（`400`、`413`、`422`）不会切换账号重试，也不会改变账号状态。TypeSafe 分组（以及路由到 TypeSafe 的 Composite 请求）调用 Messages、Chat Completions、Responses、count_tokens 时返回 `404`。

## 项目结构

```text
backend/       Go 网关、处理器、服务、数据访问、迁移
frontend/      Vue 3 前端、API、页面、状态和国际化
deploy/        Docker Compose、Dockerfile、环境和配置模板
docs/          功能、支付、API 和运维文档
openspec/      项目设计提案和变更记录
```

## 开发检查

```bash
cd backend
go test -tags=unit ./...
go test -tags=integration ./...
golangci-lint run ./...

cd ../frontend
pnpm install --frozen-lockfile
pnpm typecheck
pnpm test:run
pnpm build
```

后端使用 Go 1.27.5，前端使用 pnpm。工具未安装时必须明确记录为未执行。

## 文档索引

- [Quya自有修改台账、历史及官方合并规则](docs/quya/README.md)
- [项目交接与运维](docs/PROJECT_HANDOFF_CN.md)
- [开发指南](DEV_GUIDE.md)
- [部署说明](deploy/README.md)
- [支付功能](docs/PAYMENT_CN.md)
- [组合分组](docs/COMPOSITE_GROUPS.md)
- [异步图片任务](docs/ASYNC_IMAGE_TASKS.md)
- [后台支付接口](docs/ADMIN_PAYMENT_INTEGRATION_API.md)

请阅读 [LICENSE](LICENSE) 和 [docs/legal/](docs/legal/) 中的合规说明，并遵守上游服务条款、
隐私义务和适用法律。
