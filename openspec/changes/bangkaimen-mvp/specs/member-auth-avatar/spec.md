## ADDED Requirements

### Requirement: 共用口令 + 英文名登录并自动建成员
服务端 MUST 提供 `POST /api/auth/login`，接收 `english_name` 与 `password`。`english_name` 先 `TrimSpace` 再转小写，MUST 匹配 `^[a-z][a-z0-9_-]{1,23}$`；`password` MUST 与部署时配置的共用口令做常量时间比较。校验通过后，若该英文名不存在则创建成员，存在则复用原成员，返回 `token`、`expires_at` 与 `member`。服务端 MUST NOT 返回或记录共用口令明文。

#### Scenario: 首次登录自动创建成员
- **WHEN** 成员用合法英文名 `Benny` 和正确共用口令调用登录接口，且系统中没有 `benny`
- **THEN** 服务端创建 `english_name` 为 `benny` 的成员，返回 200、有效令牌与成员信息（含按规则拼接的 `avatar_url`）

#### Scenario: 已存在成员再次登录复用原记录
- **WHEN** `benny` 已存在，再次用 ` benny ` 和正确口令登录
- **THEN** 服务端不新建成员，返回同一个成员 ID 与新令牌

#### Scenario: 口令错误
- **WHEN** 调用登录接口时口令与配置不一致
- **THEN** 服务端返回 401，错误码 `INVALID_CREDENTIALS`，中文提示不区分「口令错误」与「英文名错误」

#### Scenario: 英文名不合法
- **WHEN** `english_name` 为空、含中文、含空格、含路径符号（如 `../x`）或长度不在 2–24 之间
- **THEN** 服务端返回 400，错误码 `INVALID_NAME`，且不创建成员

#### Scenario: 登录尝试限流
- **WHEN** 同一来源 IP 在 60 秒内登录尝试超过 10 次
- **THEN** 服务端返回 429，错误码 `RATE_LIMITED`，不再校验口令

### Requirement: 令牌鉴权与口令轮换失效
服务端 MUST 使用 HMAC-SHA256 签发不透明令牌，载荷至少包含成员 ID 与过期时间（默认 30 天，可由 `config.yaml` 的 `auth.session_ttl` 配置），签名密钥由共用口令派生。需要鉴权的 REST 接口 MUST 校验 `Authorization: Bearer <token>`。共用口令变更后，旧令牌 MUST 全部失效。客户端 MUST NOT 持久化共用口令。

#### Scenario: 缺少或无效令牌访问受保护接口
- **WHEN** 请求 `/api/snapshot` 时没有 `Authorization` 头、令牌被篡改或已过期
- **THEN** 服务端返回 401，错误码 `UNAUTHORIZED`，不返回业务数据

#### Scenario: 有效令牌访问受保护接口
- **WHEN** 请求携带有效令牌访问 `/api/snapshot`
- **THEN** 服务端返回 200 与当前快照

#### Scenario: 共用口令轮换
- **WHEN** 服务端以新的共用口令重启，客户端继续使用旧口令签发的令牌
- **THEN** 服务端返回 401 `UNAUTHORIZED`，客户端清理登录态并要求重新输入英文名与口令

### Requirement: 成员头像按配置路径拼接英文名
成员头像 URL MUST 由 `config.yaml` 的 `avatar.base_url`（默认 `/avatars/`）+ 规范化英文名 + `.` + `avatar.ext`（默认 `png`）拼接而成，例如 `/avatars/benny.png`。基础路径为相对路径时，服务端 MUST 将 `avatar.dir`（默认 `./avatars`）挂载到该路径；为绝对 URL 时，服务端只下发给客户端拼接结果，不挂载本地目录。头像文件缺失或加载失败时，H5 与桌面客户端 MUST 显示首字母圆形兜底头像。

#### Scenario: 相对路径拼接并本地提供
- **WHEN** 配置 `avatar.base_url: "/avatars/"`、`avatar.ext: "png"`，成员 `benny` 登录，且 `avatar.dir` 下存在 `benny.png`
- **THEN** API 返回的 `avatar_url` 为 `/avatars/benny.png`，`GET /avatars/benny.png` 返回图片

#### Scenario: 绝对路径只拼接不下发本地文件
- **WHEN** 配置 `avatar.base_url: "https://cdn.example.com/avatars/"`，成员 `kevin` 登录
- **THEN** API 返回 `avatar_url` 为 `https://cdn.example.com/avatars/kevin.png`，服务端不提供本地 `/avatars/` 目录

#### Scenario: 头像文件不存在时前端兜底
- **WHEN** 成员 `kevin` 登录成功，但 `kevin.png` 不存在，图片请求返回 404
- **THEN** H5 与桌面客户端的 `<img>` 触发加载失败处理，显示带首字母 `K` 的圆形兜底头像，不出现破图图标

#### Scenario: 头像路径不得被成员名穿越
- **WHEN** 请求 `/avatars/..%2f.env` 或非法文件名
- **THEN** 服务端在静态资源层返回 HTTP 404，不返回头像目录之外的文件

### Requirement: 成员名册对已登录成员可见
所有已登录成员 MUST 能在快照中看到完整成员名册，字段至少包含 `id`、`english_name`、`avatar_url`、`presence`；名册不包含共用口令、令牌或任何头像目录的物理路径。

#### Scenario: 新成员登录后出现在他人快照中
- **WHEN** 成员 `benny` 已有已认证连接，新成员 `kevin` 首次登录成功
- **THEN** 服务端向已认证连接广播 `presence.changed`，其中 `kevin` 的成员信息完整且 `presence=offline`（无桌面连接时）

#### Scenario: 未登录请求不暴露名册
- **WHEN** 未携带有效令牌请求 `/api/snapshot`
- **THEN** 服务端返回 401，不包含任何成员信息