# Gabletalk 社区版

[English](README.md) | 简体中文

**部署在自己服务器上的团队协作聊天。** 频道、讨论串、私信、文件和搜索集中在一个清爽的工作区里，员工在浏览器中使用；软件运行在你自己的服务器上，数据存在你自己的 PostgreSQL 里，可以换成你自己的名称和 Logo。

![Web 端的 #engineering 频道：消息、@提及和格式化文字](docs/buyer/images/zh/channel.webp)

## 功能

- **沟通**：公开频道和私有频道、私信和群聊；讨论串让旁支讨论不打扰主频道；@提及和表情回应。
- **找得回来**：全文搜索消息和文件，支持筛选，中文和英文都能搜；收藏消息、置顶消息和稍后提醒。
- **文件**：在任何会话里发送文件和图片；存放在本地磁盘或任意兼容 S3 的存储。
- **管理后台**：成员与邀请、访客、频道、工作区设置、消息保留期限、自定义表情、Webhook、机器人和审计日志。
- **AI 应用（MCP）**：员工可以连接支持 MCP（模型上下文协议）的 AI 助手和编程工具，让 AI 以员工本人的身份搜索、阅读和发送消息。默认关闭，由所有者开启；AI 应用只能看到该员工本人能看到的内容，所有者还可以限制为只读，或只读公开频道。
- **安全与隐私**：两步验证登录；管理员看不到自己不在其中的私信和私有频道的内容。
- **你的品牌**：产品名称、Logo 和颜色都来自一个配置文件；浅色和深色主题；内置英文和简体中文。
- **运维轻松**：只有三个容器（反向代理、应用和 PostgreSQL），安装、备份和升级都有脚本。

| 讨论串 | 搜索 | 深色主题 |
|---|---|---|
| ![在频道旁打开的讨论串](docs/buyer/images/zh/thread.webp) | ![搜索“中文”的结果，旁边是私信](docs/buyer/images/zh/search.webp) | ![深色主题下的 #design 频道](docs/buyer/images/zh/dark.webp) |

产品官网：[gabletalk.com](https://gabletalk.com)

## 许可

这是**社区版**，包含服务端和 Web 客户端。它是**源码公开（source-available），不是开源软件**：你可以免费阅读、修改源码，并**在你自己的组织内部**部署和使用；但不能出售，不能作为服务提供给他人，也不能替其他组织部署。完整条款以英文的 [`LICENSE.md`](LICENSE.md) 为准。

没有我们托管的服务，没有许可证服务器，也没有远程开关：软件完全运行在你的基础设施上。

## 版本

| | 社区版（本仓库） | 商业版 |
|---|---|---|
| 服务端和 Web 客户端，含管理后台 | ✓ | ✓ |
| 桌面端（Windows、macOS）：源码和构建脚本 | — | ✓ |
| Android 和 iOS 端：源码和构建脚本 | — | ✓ |
| 商业模块（例如消息翻译、语音视频通话），可按模块购买 | — | ✓ |
| 更新和技术支持 | 仅社区 | 一年，可续 |

购买商业版时，还可以另外购买部署服务和 App 打包上架服务。

## 商业模块

每个模块单独售卖，只买需要的就行。买家拿到的是所购模块的源码，已经和社区版合并好，可以直接构建。模块和产品其他部分一样运行在你自己的服务器上，没有许可证校验，也不连接我们的服务器。

- **桌面端**（Windows、macOS）：桌面通知、未读角标和链接直达；可常驻系统托盘；App 更新由你自己的服务器提供，并附带供员工下载的下载页。用你自己的名称构建和签名。
- **移动端**（iPhone、Android）：在手机上使用频道、讨论串和私信，支持推送通知。用你自己的 Apple 和 Google 开发者账号上架；你的服务器直接对接 Apple 和 Google，中间没有转发服务。
- **语音视频通话**：私信和群聊里的通话，频道里随进随出的通话；静音、开关摄像头、共享屏幕、拉人加入；通话结束后在会话里留下简短的通话记录。音视频经过你自己运行的媒体服务器（LiveKit，Apache-2.0 许可）；通话不录制。
- **消息翻译**：消息上的“翻译”操作，翻译成每个人自己的语言。默认关闭，由管理员开启；对接任何兼容 OpenAI 对话接口的服务，包括部署在你自己内网的模型；每个人第一次翻译前，会被告知文字会发送到哪里。

![macOS 上的桌面端，显示 #general 频道](docs/buyer/images/zh/desktop.webp)

<img src="docs/buyer/images/zh/m-list.webp" width="240" alt="iPhone 端的频道列表"> <img src="docs/buyer/images/zh/m-channel.webp" width="240" alt="iPhone 端的 #engineering 频道">

购买模块或部署、App 上架服务，请通过 [gabletalk.com](https://gabletalk.com) 联系我们。

## 部署到服务器

一台装有 Docker 的 Linux 服务器，运行三个容器：Caddy（HTTPS）、应用和 PostgreSQL。

```sh
deploy/scripts/install.sh chat.example.com admin@example.com owner@example.com
```

完整步骤、备份和升级见 [`deploy/README.md`](deploy/README.md)（英文）。邮件（SMTP）和兼容 S3 的文件存储，在安装后由所有者在管理后台配置（**管理后台 → 第三方服务**），见 [`deploy/README.md`](deploy/README.md#email-and-file-storage)。

## 换成你的品牌

产品名称、Logo、颜色和域名都来自一个文件 `branding/brand.yaml`，修改后运行 `pnpm brand`。

全部买家文档（英文）：[`docs/buyer/README.md`](docs/buyer/README.md)。

## 本地开发

需要：Docker、Go 1.26+、Node 22.12+（见 `.nvmrc`）和 pnpm（`corepack enable`）。

```sh
pnpm install
make dev        # PostgreSQL + API 服务 + Web 客户端，地址 http://localhost:5173
```

第一次运行 `make dev` 会创建 `owner@example.com` 并打印一次性密码，登录后请修改。如果 5173 或 18080 端口被占用：`WEB_PORT=5180 API_PORT=18081 make dev`。

| 命令 | 作用 |
|---|---|
| `make test` | Go 测试和 Web 单元测试（Go 集成测试需要 `TEST_DATABASE_URL`） |
| `make ci` | 全部检查：代码检查、用临时数据库跑测试、构建、许可证策略 |
| `make e2e` | 用真实服务端和数据库跑浏览器端到端测试（需要 Docker） |
| `make licenses` | 按许可证策略检查每个随软件分发的依赖 |
| `make docker-build` | 构建生产镜像 |

## 目录结构

| 路径 | 内容 |
|---|---|
| `server/` | Go 服务：HTTP API、WebSocket、后台任务、数据库迁移 |
| `apps/web/` | React Web 客户端，含 `/admin` 管理后台 |
| `packages/protocol/` | OpenAPI 和 WebSocket 事件定义、契约测试场景 |
| `packages/client-sdk/` | TypeScript SDK（REST + 实时同步） |
| `packages/i18n/` | 共用的界面文案（英文、简体中文） |
| `branding/`、`scripts/brand/` | 品牌配置文件，以及生成主题和资源的脚本 |
| `deploy/` | Docker Compose、Caddy、安装 / 备份 / 升级脚本 |
| `e2e/` | Playwright 端到端测试 |

## 许可证

本版本：[`LICENSE.md`](LICENSE.md)（英文）。第三方组件及其许可证：[`THIRD_PARTY_LICENSES.md`](THIRD_PARTY_LICENSES.md)。
