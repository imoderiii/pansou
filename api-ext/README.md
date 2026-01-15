# api-ext

该目录提供一个轻量代理服务，用于在调用 PanSou 搜索 API 后，对返回的链接进行有效性校验并过滤。

## 功能

- 透传 `POST/GET /api/search` 到 PanSou。
- 调用链接校验服务过滤无效链接。
- 透传 `GET /api/health`。

## 环境变量

- `SEARCH_API_URL`: PanSou 服务地址，默认 `http://127.0.0.1:8888`。
- `CHECK_API_URL`: 链接校验服务地址，默认 `http://127.0.0.1/api/v1/links/check`。
- `CHECK_PLATFORMS`: 校验平台列表（逗号分隔），默认 `quark,uc,baidu,tianyi,pan123,pan115,xunlei,aliyun`。
- `PORT`: 代理服务端口，默认 `1566`。

## 运行

```bash
go run api-ext/main.go
```
