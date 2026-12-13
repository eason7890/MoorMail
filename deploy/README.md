# 反向代理 / 异地访问

- **Nginx**：见 `nginx.conf`（含 SSE 关缓冲、附件体积、WebSocket、子路径注释）。
- **Caddy**：见 `Caddyfile`（自动 HTTPS，SSE `flush_interval -1`）。
- **子路径部署**：后端 env `BASE_PATH=/mail`，前端自动注入 `<base>` 与 API 前缀；Nginx 用 `location /mail/ { proxy_pass .../ ; }`。
- **飞牛 FN Connect / Tailscale**：容器监听 `0.0.0.0:8080`，由隧道/网关暴露；反代终结 TLS 时建议开启 `X-Forwarded-*` 并通过 CSP/HTTPS 访问。
