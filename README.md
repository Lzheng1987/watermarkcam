# 水印相机（WatermarkCam）

> 郑同学-水印相机 · 拍照留证、LSB 隐写防伪、服务端验真
>
> 一款开箱即用的本地水印相机：时间、星期、GPS 经纬度、地址、天气与自定义文字实时烙进画面，肉眼不可见的隐写签名让每一张照片都「验得了真身」。相册照片默认只留在浏览器本地（IndexedDB，隐私优先），也可切换为服务端集中存储（多设备共用）。

![Go](https://img.shields.io/badge/Go-1.26.1%2B-00ADD8?logo=go)
![License](https://img.shields.io/badge/License-MIT-green.svg)
![Platform](https://img.shields.io/badge/Platform-Windows%20%7C%20Linux%20%7C%20macOS-lightgrey)

- 版本：v1.7（代码版本 1.0.1）
- 技术栈：Go 1.26.1 + 原生 HTML/CSS/JS + 纯 Go SQLite（无 CGO）
- 许可：[MIT](LICENSE)
- 运行形态：**单文件可执行程序**（内嵌 Web 前端 + SQLite 数据库 + 自动生成 TLS 证书）

---

## 目录

- [一、产品概述](#一产品概述)
- [二、核心特性](#二核心特性)
- [三、技术架构](#三技术架构)
- [四、快速开始](#四快速开始)
- [五、配置说明](#五配置说明)
- [六、使用指南](#六使用指南)
- [七、API 参考](#七api-参考)
- [八、数据与安全设计](#八数据与安全设计)
- [九、版本演进](#九版本演进)
- [十、目录结构](#十目录结构)
- [十一、开发测试](#十一开发测试)
- [十二、已知限制](#十二已知限制)
- [十三、开源协议](#十三开源协议)

## 一、产品概述

面向取证留痕、工程验收、外勤打卡、资产盘点、保险查勘等场景的工具。用户在浏览器打开即用：

- **拍摄**：浏览器调用摄像头（HTTPS 安全上下文），水印实时叠加在预览区，所见即所得
- **水印**：日期时间 / 星期 / GPS 经纬度 / 地址 / 天气 / 自定义多行文字，位置、字号、颜色、背景条可调
- **防伪**：拍摄元数据经服务端 HMAC-SHA256 签名后以 **LSB 隐写** 方式嵌入 PNG 像素，肉眼不可见
- **验真**：上传任意图片，前端本地提取隐写信息，仅将元数据发给服务端比对登记记录，输出权威验真报告
- **隐私 / 集中二选一**：`config.json` 的 `storage.mode` 决定照片落在 `client`（浏览器本地，默认）还是 `server`（服务端集中存储，多设备共用）

更偏向产品视角的介绍见 [产品介绍.md](产品介绍.md)。

## 二、核心特性

| 特性 | 说明 |
|---|---|
| 📷 相机拍摄 | `getUserMedia` 调用摄像头，HTTPS 下可用；水印实时叠加预览，所见即所得 |
| 🖼️ 水印引擎 | 时间/星期/GPS/地址/天气/自定义文字多行渲染；四角定位；半透明圆角背景条；字号（10–100%）与颜色可调；自动探测系统中文字体（雅黑/黑体/PingFang/Noto） |
| 🕵️ LSB 隐写 | 拍摄元数据（JSON）+ HMAC-SHA256 签名写入 PNG 像素最低有效位，容量内无损可提取 |
| 🛡️ 服务端验真 | 前端提取隐写 → 仅上传元数据 → 服务端验签 + 比对登记记录 → genuine / forged / modified / no_stego 等判定 |
| 🔐 防伪签名 | 密钥仅存服务端，前端签名实时申请；篡改任何元数据字段（含水印文字）都会导致签名失效 |
| 📂 相册 | 支持查看详情、下载原图、**批量删除**、**ZIP 打包下载**；存储位置可配置：`client` = IndexedDB（默认，隐私优先），`server` = 服务端 `assets/photos`（多设备共用同一相册） |
| 🌐 内置 HTTPS | 程序自动生成自签名 CA 证书（覆盖 localhost 与局域网 IP，可安装到手机作为受信任凭据），摄像头无需额外配置 |
| 💾 内嵌数据库 | 纯 Go SQLite（`modernc.org/sqlite`，无 CGO），单文件部署，零外部依赖 |
| 🗺️ 地图/天气可选 | 高德 / 百度双服务商互为备份，自动故障切换，错误码中文诊断 + 一键自检接口 |

## 三、技术架构

```
┌────────────────────────── 浏览器（前端） ──────────────────────────┐
│  index.html / style.css / app.js（已 embed 进 exe）                 │
│                                                                     │
│  📷 拍照 ─→ canvas 水印渲染（所见即所得）                            │
│  🔐 隐写：meta JSON + 服务端签名 ─→ LSB 嵌入 PNG 像素                │
│  📂 相册：IndexedDB（Blob 本地存储）＋ ZIP 打包（自研 store 实现）     │
│  🕵️ 验真：本地提取 LSB → 校验完整性 → 仅上传 meta JSON               │
└──────────────┬──────────────────────────────┬───────────────────────┘
               │ HTTPS :10002（唯一入口，摄像头需安全上下文）
┌──────────────▼───────────────────────────────────────────────────────┐
│                         服务端（Go 单 exe）                           │
│  · POST /api/sign         为前端元数据签发 HMAC 防伪签名              │
│  · POST /api/register     登记照片元数据（client 模式，不接收图片）    │
│  · POST /api/photos/store 接收照片本体（server 模式，存图+入库+phash） │
│  · GET|DELETE /api/photos[/{id}] 服务端相册列表/详情/删除             │
│  · POST /api/verify-meta  验签 + 比对登记记录，返回验真报告           │
│  · GET /api/geo/reverse · GET /api/weather · GET /api/maps/selftest   │
│  · SQLite（data/watermark.db）＋ 自签名 TLS 证书（data/*.pem）        │
│  · assets/photos、assets/thumbs（仅 server 模式写入）                 │
└──────────────────────────────────────────────────────────────────────┘
```

> 两种模式由 `config.json` 的 `storage.mode` 决定，详见「配置说明」。

### 隐写数据格式（前后端互操作）

```
payload = [magic "WM1\0"(4) | version(1) | dataLen(4, BE) | meta-JSON | sha256(data)(32)]
嵌入方式：按像素 RGB 最低位（LSB），行优先扫描
```

### 防伪签名

- 算法：`HMAC-SHA256(密钥, 规范化 JSON(meta))`
- 规范化：meta 字段按 key 字典序序列化，保证前后端签名一致
- 签名覆盖字段：`app / version / photoId / shotAt / latitude / longitude / location / customText(水印文字) / device / sha256 / width / height / createdAt`

## 四、快速开始

### 方式一：从源码构建（推荐）

需要 **Go 1.26.1 或更高版本**（见 `go.mod`）：

```bash
# Windows（PowerShell / Git Bash）
go build -ldflags "-s -w" -o watermarkcam.exe .

# Linux / macOS
go build -ldflags "-s -w" -o watermarkcam .

# 启动
./watermarkcam.exe          # Windows
./watermarkcam              # Linux / macOS
```

首次启动会自动生成 `config.json` 模板、`data/` 数据库、防伪密钥与自签名 TLS 证书。

> 如需带密钥运行，可先 `cp config.example.json config.json` 再按需求编辑；`config.json` 已加入 `.gitignore`，不会被误提交。

### 方式二：使用已编译好的可执行文件

将构建出的 `watermarkcam` / `watermarkcam.exe` 与 `config.json`（可选）放在同一目录，双击或命令行运行。

### 启动后访问

| 入口 | 地址 | 用途 |
|---|---|---|
| HTTPS（唯一入口） | `https://localhost:10002` | 摄像头可用，首次需点「高级 → 继续前往」信任自签名证书 |
| 手机同局域网 | `https://<本机IP>:10002` | 启动日志会自动打印局域网地址 |

> 默认**仅监听 HTTPS**（10002），不开放 HTTP。摄像头必须在安全上下文（HTTPS）下才能调用，因此 HTTP 入口已默认关闭。

### 常用参数

```bash
./watermarkcam.exe -https-port=10002 -secret=my-secret-key
```

- `-https-port`：HTTPS 端口（默认 10002）
- `-port`：可选的 HTTP 端口（**默认 0 = 不启用**；传如 `-port=10001` 才会额外监听 HTTP，仅作兼容访问，摄像头不可用）
- `-secret`：防伪签名密钥（默认首次启动随机生成并持久化到 `data/secret.key`；部署多实例时务必用 `-secret` 或环境变量 `WATERMARK_SECRET` 固定）

## 五、配置说明

与可执行文件同级的 `config.json` 用于控制**高德 / 百度地图接口**、**天气功能**开关与密钥，以及**相册照片的存储位置**。仓库中提供的是无密钥模板 [`config.example.json`](config.example.json)，首次启动也会自动生成同内容模板。

```json
{
  "maps": {
    "provider": "amap",              // 首选服务商：amap（高德）| baidu（百度）
    "amap":  { "enabled": false, "key": "", "secret": "" },  // key = 高德「Web服务」Key
    "baidu": { "enabled": false, "ak": "", "sk": "" }        // ak = 百度「服务端」AK
  },
  "weather": { "enabled": true, "provider": "auto" },         // auto = 跟随 maps.provider
  "storage": { "mode": "client" }     // 相册存储：client=浏览器本地 | server=服务端
}
```

- `enabled: true` 且填了密钥才算启用；两个都启用时，首选失败**自动切换**到另一个
- **密钥只留在服务端**，前端通过 `/api/geo/reverse`、`/api/weather` 间接调用，永不外泄
- 修改后**重启服务**生效（启动日志会打印当前启用的服务商与相册存储位置）
- `secret`（高德）/ `sk`（百度）仅在服务商开启了签名校验时才需要；程序默认不带签名请求，接口要求时自动补签，因此**留空最省事**
- ⚠️ 请不要把填有真实密钥的 `config.json`、`data/` 目录提交到任何公开仓库（本仓库 `.gitignore` 已默认排除）

### 相册存储位置（`storage.mode`）

| 值 | 照片存在哪 | 服务端有什么 | 适用 |
|---|---|---|---|
| `client`（默认） | 浏览器 IndexedDB，**图片本体不上传** | 仅元数据 + 签名（一行登记记录） | 隐私优先、单机使用 |
| `server` | 上传到服务端 `assets/photos/`，同时生成 `assets/thumbs/` 缩略图 | 照片文件 + 元数据 + SHA-256 + pHash | 多设备共用相册、集中留档、后台归档 |

- 服务端模式下会额外登记**最终 PNG 的文件哈希**与**感知哈希（pHash）**，因此除了 `POST /api/verify-meta`（元数据比对）之外，`POST /api/verify`（上传图片）也能做**图像级精确比对**：原图 → 原始真品，被转码/编辑 → 提示相似度
- 服务端保存时会把图片重新编码为 PNG，**像素无损**，隐写信息完整保留，验真结果与本地模式完全一致
- 客户端模式下 `POST /api/photos/store` 会拒绝接收照片（返回 `409` 并提示改配置），防止误传
- 切换模式不会迁移已有照片：从 `server` 切回 `client` 后，相册只显示本地 IndexedDB 的照片，服务端文件仍在 `assets/photos/` 中未被删除

#### ⚠️ 最常见的配置错误：Key 类型选错

高德必须申请 **「Web服务」** 类型 Key（不是「Web端 / JS API」），百度必须申请 **「服务端」** 类型 AK。
类型不对时高德返回 `USERKEY_PLAT_NOMATCH / 10009`，表现为「定位成功但地址为空」。

排查方式（任选其一）：

```bash
# 启动时日志会自动联网自检，打印中文诊断与修复建议
#   [地图自检] 高德：地址解析失败 → 高德逆地理编码失败：Key 类型不匹配：…
#   [地图自检] 高德：修复建议 → 请到 https://console.amap.com …

# 或手动查看（JSON，含每个服务商的可用性、地址样例、天气与修复建议）
https://localhost:10002/api/maps/selftest
```

常见错误码对照（程序已内置中文提示）：

| 错误码 | 含义 | 处理 |
|---|---|---|
| 高德 10009 | Key 平台类型不匹配 | 改申请「Web服务」类型 Key |
| 高德 10007 | 数字签名校验失败 | `secret` 与控制台安全密钥不一致；未开启签名则留空 |
| 高德 10010 / 10005 | IP 白名单限制 | 删除白名单或加入本机公网出口 IP |
| 高德 10003 / 10004 | 超配额 / 过频繁 | 更换 Key 或稍后重试 |
| 高德 20003 | 解析结果为空 | 坐标在境外/海上，属正常 |
| 百度 3 / 5 / 200 / 201 | AK 权限问题 | 确认是「服务端」类型 AK、未被禁用、未删除 |
| 百度 203 | APP 类型错误 | 需「服务端」类型 AK，不是浏览器端/移动端 |
| 百度 **211** | **APP SN 校验失败** | 该 AK 开启了「SN 校验」，必须填对 `sk`（控制台 Security Key）；想免签名就把校验方式改成 IP 白名单 `0.0.0.0/0` 并留空 `sk` |
| 百度 210 | APP IP 校验失败 | IP 白名单填 `0.0.0.0/0`，或改用 SN 校验 |
| 百度 240 | APP 服务被禁用 | 到控制台为该 AK 勾选「逆地理编码」「天气」服务 |

## 六、使用指南

### 1️⃣ 拍摄水印照片

1. 打开 **https://localhost:10002**（摄像头需 HTTPS）
2. 点击 **🎥 打开相机**，水印实时叠加在预览区（时间每秒刷新）
3. （可选）点击 **⚙️ 水印设置** 展开面板：开关时间/GPS/背景条、输入多行自定义文字（刷新后保留）、选位置/字号/颜色；点击 **📍 获取当前位置** 自动定位（经纬度只读不可手改）
4. 点击 **📷 拍照** —— 一步完成：拍摄 → 水印渲染 → 服务端签名 → 隐写嵌入 → 本地相册保存 → 服务端登记
5. 拍照按钮旁出现 **⬇️ 下载原图**，随时保存 PNG 原图（含隐写，可验真）

> ⚠️ 请保存 PNG 原图用于验真；微信/QQ 等转发会进行有损压缩，破坏隐写信息。

### 2️⃣ 相册管理

- 点击顶部 **相册** Tab：查看全部水印照片（`client` 模式标题显示「本地相册 N 张（仅本浏览器）」，`server` 模式显示「服务端相册 N 张（多设备共用）」）
- 点击单张卡片：查看详情 / 下载原图 / 删除；详情页会标注该照片的存储位置（💾 本浏览器 / ☁️ 服务端）
- **☑️ 批量操作**：进入选择模式 → 全选 / 勾选多张 → **🗑️ 删除选中** 或 **📦 打包下载**（自动生成 ZIP，照片以拍摄时间命名；服务端模式会先把图片拉到本地再打包）

### 3️⃣ 验真

1. 点击顶部 **验真** Tab
2. 拖拽或选择待验证图片（PNG / JPG）
3. 前端在**本机**提取隐写信息 → 仅将元数据上传服务端比对
4. 输出验真报告：

| 判定 | 含义 |
|---|---|
| ✅ 验证通过 · 原始真品 | 隐写完整 + 签名有效 + 与服务端登记记录一致 |
| ✅ 隐写验证通过 · 服务端无登记 | 签名有效、未遭修改，但无登记记录（登记未完成或换实例） |
| ❌ 伪造/篡改 | 防伪签名校验失败：元数据被改过或非本服务签发 |
| ⚠️ 元数据不一致 | 签名有效但字段与登记记录不符 |
| ？ 未检测到隐写信息 | 非本工具生成 / 有损压缩（如微信传输）/ 被裁剪重新保存 |

## 七、API 参考

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/ping` | 健康检查，返回版本与时间 |
| GET | `/api/stats` | 统计：照片总数、今日数、验真次数 |
| GET | `/api/config` | 下发前端能力开关（地图/天气/**相册存储模式**），**不含任何密钥** |
| GET | `/api/maps/selftest` | 地图服务自检：逐个探测已启用的服务商，返回地址/天气可用性与可操作的修复建议 |
| GET | `/cert` | 下载自签名证书（`watermarkcam-ca.crt`），供手机/平板安装信任后访问 HTTPS |
| POST | `/api/sign` | 请求体 `{"meta":{...}}`，返回 `{"sig":"..."}`（前端签名） |
| POST | `/api/register` | 请求体 `{"meta":{...}}`，登记元数据（**client 模式**，不接收图片） |
| POST | `/api/verify-meta` | 请求体 `{"meta":{...}}`，验签 + 比对登记记录，返回验真报告 |
| POST | `/api/photos/store` | `multipart/form-data`：`file`=PNG、`meta`=元数据 JSON（含签名）、`settings`=水印设置（可选）。**server 模式**下保存照片到服务端；client 模式返回 409 |
| GET | `/api/photos` | 服务端相册分页列表 `?page=&pageSize=`（单页上限 100） |
| GET | `/api/photos/{id}` | 服务端照片详情 |
| DELETE | `/api/photos/{id}` | 删除服务端照片记录与文件 |
| GET | `/api/geo/reverse` | 逆地理编码：`?lat=&lng=[&provider=amap\|baidu]`，返回地址名称/省市区/adcode |
| GET | `/api/weather` | 天气实况：`?lat=&lng=[&provider=...]`，返回天气/温度/风力/湿度 |
| POST | `/api/upload` | （早期服务端渲染模式保留兼容）上传并生成水印照片 |
| POST | `/api/verify` | （早期服务端渲染模式保留兼容）上传图片验真；server 模式下可做图像级比对 |
| GET | `/` `/app.js` `/style.css` | 内嵌前端静态资源 |
| GET | `/assets/...` | server 模式下的照片与缩略图文件 |

> `client` 模式（默认）走 `sign / register / verify-meta` 三接口；`server` 模式照片保存走 `sign / photos/store`，相册增删改用 `GET|DELETE /api/photos` 系列。

## 八、数据与安全设计

| 项目 | 说明 |
|---|---|
| 照片存储 | `storage.mode=client`（默认）：浏览器 IndexedDB（库 `watermarkcam`，store `photos`），**服务端不保存照片**；`storage.mode=server`：`assets/photos`（原图 PNG）+ `assets/thumbs`（480px 缩略图）+ SQLite 记录 |
| 元数据登记 | 服务端 SQLite `photos` 表（photoId/拍摄时间/经纬度/哈希/签名等）；client 模式只有元数据无图片，server 模式额外存最终 PNG 的 SHA-256 与 pHash |
| 验真日志 | SQLite `verify_logs` 表，记录每次验真结论 |
| 防伪签名 | 密钥 `data/secret.key`（0600 权限），前端每次拍照实时向 `/api/sign` 申请签名，密钥不出服务端 |
| 传输安全 | 仅 HTTPS 10002，内置自签名证书（ECDSA P-256，有效期 825 天以兼容 iOS/Android，含 `CA:TRUE` 可安装为受信任凭据）；HTTP 默认关闭，可用 `-port` 显式开启 |
| 完整性 | 隐写载荷内嵌 sha256 校验；照片 SHA-256 存于元数据 |
| 经纬度 | 仅由浏览器定位获取，输入框只读，不可人工修改（防伪） |
| 密钥隔离 | 地图/天气第三方密钥只存于本地 `config.json`，**本仓库不包含任何真实密钥**；`/api/config` 仅下发开关状态 |

## 九、版本演进

| 版本 | 说明 |
|---|---|
| v1.0 | 服务端模式：图片上传、Go 水印引擎、LSB 隐写、验真（genuine/reencoded/tampered/forged/no_stego + pHash） |
| v1.1 | 架构重构：照片本地化（canvas 水印 + JS 隐写 + IndexedDB），服务端仅签名/登记/元数据验真；手动经纬度；默认字号 25%；多行水印文字 |
| v1.2 | 相机水印实时叠加预览；取消选图与地址功能；经纬度只读；自定义文字 localStorage 持久化并**纳入防伪签名**；相册批量删除 + ZIP 打包下载；数量移入相册功能区 |
| v1.3 | 拍照即生成（合并拍照与生成按钮）；下载原图按钮移至拍照按钮旁 |
| v1.4 | 移除生成成功大图区域；水印设置折叠为按钮（置于打开相机旁）；相册功能区间距优化 |
| v1.5 | 端口调整为 10001/10002；**默认仅监听 HTTPS 10002**，HTTP 改为可选（`-port` 指定才启用） |
| v1.6 | 新增 exe 同级 `config.json`：可开关百度地图 / 高德地图接口，实现地址解析（坐标 → 地址名称）与天气显示；地址、天气可加入水印并**纳入防伪签名** |
| v1.6.1 | 地图接口数字签名改为「按需启用」（高德 sig / 百度 sn 仅在接口要求时才带）；新增地图错误码中文诊断表、`/api/maps/selftest` 自检接口与启动自动自检日志；前端地址解析失败时显示可读原因；证书改为 `CA:TRUE` + 825 天有效期并新增 `/cert` 下载入口 |
| v1.6.2 | 修复百度 SN 签名算法（补上 `urlencode(path?query + sk)` 整体编码这一步，此前必报 211）；SN 重试触发条件由错误的 102 改为 **211**；补全百度状态码中文表（210/211/240/203 等）与对应修复建议 |
| v1.7 | `config.json` 新增 `storage.mode`：相册照片可在「浏览器本地 IndexedDB」与「服务端集中存储」之间切换；服务端模式新增 `POST /api/photos/store` 存图接口（保存 PNG + 缩略图，登记最终文件哈希与 pHash），前端相册/详情/批量删除/打包下载按模式自动切换；client 模式下 store 接口拒绝接收照片 |

> ⚠️ v1.2 起签名域新增 `customText` 字段，**更早版本生成的照片验真会显示"伪造/篡改"**，需用新版重新生成。

## 十、目录结构

```
watermarkcam/
├── main.go                 # 入口：HTTPS 监听（HTTP 可选）、路由、日志
├── cert.go                 # 自签名 TLS 证书生成与加载
├── config.go               # config.json 配置加载（地图/天气/相册存储位置，支持注释）
├── config.example.json     # 无密钥配置模板（复制为 config.json 后填写自己的密钥）
├── maps.go                 # 百度/高德 逆地理编码 + 天气 + WGS84→GCJ02 坐标转换
├── handlers_maps.go        # /api/config、/api/geo/reverse、/api/weather、/api/maps/selftest
├── db.go                   # SQLite 数据层（photos / verify_logs）
├── watermark.go            # 服务端水印引擎（中文字体、多行、圆角背景条）
├── stego.go                # LSB 隐写 + HMAC 签名（前后端格式一致）
├── verify.go               # 验真引擎（验签/比对/感知哈希）
├── handlers.go             # HTTP API
├── util.go / font.go       # 图片处理与字体探测
├── web/                    # 前端（embed 进可执行文件）
│   ├── index.html
│   ├── style.css
│   └── app.js              # 水印渲染 / LSB / 相册(本地 or 服务端) / 批量操作 / ZIP / 验真
├── tools/                  # 开发测试脚本
│   ├── stego-test.js        # 前后端 LSB 格式互操作测试
│   ├── e2e-test.js          # 前端本地模式端到端回归
│   ├── server-store-test.js # 服务端相册模式回归
│   ├── take-screenshots.js  # 页面截图脚本
│   ├── genimg/              # 测试图片生成工具
│   └── tamperimg/           # 测试图片篡改工具
├── README.md               # 使用与开发文档
├── 产品介绍.md              # 产品视角简介
├── LICENSE                 # MIT 开源协议
└── .gitignore              # 排除密钥、运行时数据与编译产物
```

> 运行时会自动生成 `config.json`、`data/`（数据库、防伪密钥、TLS 证书）与 `assets/`（server 模式照片），这些本地数据均被 `.gitignore` 排除，不包含在源码仓库中。

## 十一、开发测试

先启动服务（`https://localhost:10002`），再运行 Node.js 回归脚本：

```bash
node tools/stego-test.js
node tools/e2e-test.js
node tools/server-store-test.js
```

> 测试脚本会调用本地运行中的服务；`tools/genimg` 与 `tools/tamperimg` 用于生成测试图片，不属于运行时依赖。

## 十二、已知限制

1. **摄像头需 HTTPS**：服务默认只提供 `https://localhost:10002`；自签名证书首次访问需手动信任。
   - 桌面浏览器：点「高级 → 继续前往」信任一次即可
   - **手机/平板**：用手机浏览器打开 `https://<本机IP>:10002/cert`（若已用 `-port` 开启 HTTP 也可用 `http://`）下载证书 → Android：设置 → 安全 → 加密与凭据 → 安装证书（CA 证书）；iOS：Safari 下载后在「设置 → 已下载描述文件」安装，并在「通用 → 关于本机 → 证书信任设置」启用完全信任。安装后访问 `https://<本机IP>:10002` 不再报「证书不受信任」，摄像头可用。
   - 日志中 `TLS handshake error ... unknown certificate` 即设备尚未信任该自签名证书，属预期现象
   - 换网络环境或证书临近到期（<30 天）时，程序会自动重新生成包含新局域网 IP 的证书
2. **转发破坏验真**：微信/QQ 等有损压缩会破坏 LSB 隐写，转发后的图片无法验真（提示无隐写信息），请始终保留并转发 PNG 原图
3. **本地相册限浏览器**（仅 `storage.mode=client`）：IndexedDB 与浏览器/设备绑定，清缓存或换浏览器会丢失本地照片（可先用「打包下载」备份）；需要多设备共用或长期留档时，把 `storage.mode` 改成 `server` 即可；注意 `server` 模式下拍照时**照片本体会上传到服务端**（大图约数 MB，走内网通常很快），而验真页始终是「本机提取隐写 + 只上传元数据」，不传图
4. **服务端无照片**：若服务端登记记录被清理，验真仍可通过签名验证完整性，但提示"服务端无登记"
5. **签名域向后兼容**：v1.2 前生成的照片验真会报伪造，需用新版重新生成
6. **地图/天气需自备密钥**：未配置 `config.json` 时地址解析与天气不可用（开关自动置灰），不影响拍照、水印、隐写、验真等核心功能
7. **坐标系说明**：浏览器定位为 WGS-84；调用高德接口前服务端已自动转换为 GCJ-02，百度接口直接使用 `coordtype=wgs84ll`，无需前端处理

## 十三、开源协议

本项目采用 [MIT License](LICENSE) 开源，可自由使用、修改与分发，但请保留版权声明。

Copyright (c) 2026 郑同学
