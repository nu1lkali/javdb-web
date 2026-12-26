# javdb-web

一个独立的、非官方的 JavDB 命令行客户端、Go SDK 与本地 Web 工作台。

它把同一套上游读取能力包装成三种使用方式：终端命令、可导入的 Go 包、浏览器界面。所有请求都从本机主动发出，不依赖任何第三方中转服务。本项目与 JavDB 及其运营方没有任何关联，也不代表其立场。

---

## 核心功能

### 命令行

- 搜索影片（`javdb search`）、查看详情、评论、磁力资源
- 浏览站点分类、标签、榜单、TOP250
- 按演员、系列、片商、发行商、导演等维度查看作品
- 管理个人想看 / 看过记录与自建清单
- 图片反向搜索与资源探测
- 多账号登录、切换与状态检查；支持最新 App 的图形验证码登录流程

运行 `javdb --help` 查看全部命令。

### Go SDK

`github.com/nu1lkali/javdb-web/sdk` 提供与 CLI 一致的能力面：搜索、详情、浏览、实体作品、磁力、榜单、清单、用户信息、图片资源等。登录支持密码登录和最新 App 的验证码挑战登录：`FetchLoginCaptcha` 获取图片与挑战，`LoginWithCaptcha` 使用同一客户端提交答案。所有公开方法都有类型定义与错误处理，可直接嵌入其他 Go 程序。

```go
import javdb "github.com/nu1lkali/javdb-web/sdk"
```

### 本地 Web 工作台

```bash
javdb web
```

默认监听 `127.0.0.1:8765`，可用 `--addr` 修改绑定地址。页面包括：

- **发现**：首页海报墙、最近更新、随机推荐、热门评论
- **浏览 / 榜单 / TOP250**：分类与排行的分页浏览
- **搜索与详情**：影片检索、详情抽屉、评论与磁力列表
- **清单与实体**：清单详情、演员 / 系列 / 片商等作品集
- **采集**：多维度采集（清单、演员影片、最近更新、排行榜、搜索等），支持分页、去重、增量记录与后台任务队列
- **任务**：长任务实时进度、Excel 报告、TXT 链接导出；保留类型（主磁力 / 中字 / LTX / ED2K）在下载时选择，每部影片只导出一条链接（优先所选类型，没有则回退主磁力），TXT 行数不超过清单条目数，Excel 最后一列同步给出“保留链接”；磁力抓取按清单保存断点，中断、换账号或重启后重跑同一清单会跳过已抓取的影片，只补剩余部分
- **模型**：验证码识别模型（ddddocr ONNX）与 ONNX Runtime 按需下载并校验 SHA-256，可用 `javdb model list` / `javdb model install ddddocr/common-old@r1` 管理
- **账号**：多账号轮询、批量检测、有效性区分与状态徽标；Web 登录会先展示图形验证码，再提交账号密码
- **日志**：实时事件流，时间精确到年月日

任务采用串行后台执行，避免并发请求触发上游限流。随机间隔可在任务页调整，修改后立即作用于正在运行的任务的下一轮请求。

---

## 安装与运行

### 从源码构建

需要 Go 1.27 或更高版本。

```bash
git clone https://github.com/nu1lkali/javdb-web.git
cd javdb-web
go build -o javdb ./cmd/javdb
./javdb --help
```

Windows 下构建产物为 `javdb.exe`。

### 使用脚本

仓库提供 `scripts/build.sh` 等构建辅助脚本，可按需调用。

### 容器

项目根目录包含 `Dockerfile`，可按常规方式构建镜像。

---

## 配置

配置由 `javdb config` 管理，存储在用户配置目录中。查看路径：

```bash
javdb config path
```

常用配置项：

| 键 | 说明 |
| --- | --- |
| `host` | 自定义上游域名 |
| `proxy` / `https_proxy` | 代理设置 |
| `auto_relogin` | 令牌失效时自动重新登录 |
| `lang` | 输出语言 |
| `log_level` / `log_format` | 日志级别与格式 |
| `reverse_search.*` | 图片反向搜索的缓存、重试与超时 |
| `assets.probe.*` | 资源探测开关与并发度 |

示例：

```bash
javdb config set auto_relogin true
javdb config set proxy http://127.0.0.1:7890
javdb config get auto_relogin
```

登录信息单独保存在账号存储中：

```bash
javdb auth login
javdb auth list
javdb auth check
javdb auth use <user_id>
```

未登录时公开搜索与磁力读取仍可使用；个人清单、观看记录等功能需要先登录。

最新 App 登录要求先取图形验证码再提交会话。CLI 与 Web 工作台都已按该流程实现；Web 端验证码 key 只保存在服务端，浏览器只拿到一次性挑战和图片。令牌失效（如 `JWTVerificationError`）时，开启自动重登后会取新验证码并用本地 ddddocr ONNX 模型识别后重新登录，识别失败按重试策略换图重试（`javdb config get/set captcha.retry.max_retries`、`captcha.retry.strategy`，默认 `random` 最多 5 次）；首次使用会自动下载识别模型与运行库，也可在账号弹窗或 `javdb model install` 手动安装。账号弹窗内可查看模型是否就绪。CLI 可用 `javdb auth login --ocr` 走同一套识别重试流程。

App API 请求使用 X-JD v2 签名（App 1.9.44 / UA `Dart/3.14 (dart:io)`），旧的 `jdsignature` 已被服务端拒绝。客户端首次请求会自动调用 `POST /api/v2/devices` 登记设备，随后用服务端签发的 `device_id` / `device_secret` 对请求签名；凭据保存在 `~/.javdb-cli/device.json`（权限 0600），各请求共享，失效时自动重新登记并重签。验证码登录按表单编码且只提交一次，避免重放已消费的验证码。SDK 默认在内存中保存设备凭据，调用方可通过 `WithDeviceStore` / `WithDeviceCredentials` 注入自己的存储或预置凭据。

---

## 使用方式

### 终端

```bash
javdb search "番号或关键词"
javdb detail <番号>
javdb magnets <番号>
javdb rankings movies
javdb top250
javdb tags
javdb collections actors
javdb want
javdb web
```

### Web 工作台

启动 `javdb web` 后打开提示的地址。采集任务的一般流程：

1. 在「任务」页选择采集维度并填写参数
2. 设置请求随机间隔（修改即时生效）
3. 提交任务，在「任务」页查看进度
4. 完成后下载 Excel 报告；需要 TXT 时选择版本再下载

增量采集记录保存在本地状态文件中，可在「任务」页按当前范围清空。

### 作为库使用

```go
client := javdb.NewClient()
res, err := client.Search(ctx, javdb.SearchParams{Keyword: "关键词"})
if err != nil {
    return err
}
for _, movie := range res.Items {
    fmt.Println(movie.Number, movie.Title)
}
```

---

## 目录结构

```
cmd/javdb/              CLI 入口
internal/cli/           Cobra 命令定义
internal/javdb/appapi/  上游 API 的底层实现（端点、编解码、路由）
internal/session/       会话、令牌、账号池
internal/storage/       本地存储
internal/web/           本地 HTTP 服务、采集引擎、任务系统、前端静态资源
sdk/                    公开 Go SDK
docs/                   使用与开发文档
scripts/                构建与辅助脚本
build/ ci/ tools/       发布与检查工具
```

---

## 数据来源

所有影片信息、图片与磁力资源均来自 JavDB 公开可访问的页面与接口，由本机程序按需读取。项目不缓存或分发上游内容，不提供任何托管服务，也不保证上游数据的完整性、准确性或持续可用性。

使用本项目时请遵守所在地区的法律法规以及 JavDB 的服务条款。请勿用于任何侵犯版权或违反适用法律的场景。

---

## 免责声明

本项目是个人学习与工具集成用途的非官方实现，与 JavDB 及其运营方无隶属、授权或背书关系。项目按「现状」提供，不附带任何明示或暗示的保证；因使用本项目产生的任何后果由使用者自行承担。
