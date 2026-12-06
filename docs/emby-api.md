# Go-Emby MIT 源码版接口速查

本文仅说明使用 `compose.source.yaml` 构建的公开源码版。官方预构建镜像不在此文档范围内。这里只列常用接口，不代表完整实现 Emby API；实际客户端兼容性仍需测试。

## 客户端对接

Emby 兼容入口可使用根路径或 `/emby` 前缀。登录后保存响应里的用户 ID、访问令牌与客户端设备 ID。以下路径示例省略认证头；不要把真实令牌或带签名的播放地址贴到工单里。

| 用途 | 接口 |
| --- | --- |
| 发现服务器 | `GET /System/Info/Public` |
| 用户登录 | `POST /Users/AuthenticateByName` |
| 浏览媒体库 | `GET /Users/{userId}/Views` |
| 浏览媒体与查看详情 | `GET /Items`、`GET /Items/{id}` |
| 获取图片 | `GET /Items/{id}/Images/{type}` |
| 获取播放信息 | `/Items/{id}/PlaybackInfo` |
| 回报播放状态 | `POST /Sessions/Playing`、`POST /Sessions/Playing/Progress`、`POST /Sessions/Playing/Stopped` |
| 退出登录 | `POST /Sessions/Logout` |

使用播放信息返回的播放地址；远程媒体可返回重定向，客户端应跟随重定向。本地媒体可按需使用 HTTP Range。源码版不提供服务器视频转码。字幕只使用实际返回的可用地址，不应从管理功能名称推断支持范围。

## 管理后台

以下是公开源码中已注册的管理入口。应使用管理员会话，不把客户端登录权限或普通 API Key 当成后台权限。

| 功能 | 路径 |
| --- | --- |
| 媒体库和目录 | `/admin/libraries`、`/admin/library-folders`、`/admin/directories` |
| 扫描及计划 | `/admin/scan`、`/admin/scan-all`、`/admin/scan-control`、`/admin/scan-schedule` |
| 媒体信息及手工编辑 | `/admin/media-info`、`/admin/media-info/restore`、`/admin/media-item`、`/admin/cover` |
| 基础账号及 API Key | `/admin/users`、`/admin/user-identity`、`/admin/keys` |
| 备份、日志和状态 | `/admin/backup`、`/admin/logs`、`/admin/status` |

文件管理使用独立路径，不加 `/emby` 前缀，也不使用媒体 Item ID：

- `GET /api/files`：浏览目录。
- `POST /api/files/rename`：重命名。
- `DELETE /api/files`：删除文件或目录。

接口和部署说明均以具体公开版本为准。报告问题时请注明提交或版本、客户端、请求方法和脱敏响应。
