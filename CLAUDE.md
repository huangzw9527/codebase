# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## 仓库内容

本目录存放两个互不相关的运维产物，它们都运行在同一台 Linux 主机上，但并不构成一个统一的项目：

- `webhook.py` —— 独立的 Python 3 Webhook 转发服务（仅依赖标准库，无第三方依赖）。
- `nvidia_h20_exporter` —— 预编译、已 strip 的 Go ELF 二进制文件（针对 NVIDIA H20-3e GPU 的 Prometheus exporter）。源码不在本仓库中。
- `nvidia_h20_exporter.service` —— 对应的 systemd unit，以用户 `nvidia-exporter` 运行上述二进制，监听端口 `62742`，指标路径 `/metrics`。

宿主机文件系统为 Windows（`D:\codebase`），但两个产物均面向 Linux 部署。请勿在本地直接执行该 ELF 二进制。

## webhook.py

运行方式：`python3 webhook.py`（无参数、无虚拟环境、无 requirements 文件）。仅使用标准库。

修改前需要了解的行为：
- 监听 `0.0.0.0:20000`，将每一个 `POST` 请求转发到 `FORWARD_URL`（在文件顶部硬编码）。
- 当 payload 缺失 `UUID` 字段，或任意字段的值为 `None` 或 `""` 时，返回 400 拒绝转发。空值校验仅遍历顶层字段 —— 嵌套对象不参与校验。
- 在转发前，将 `payload["UUID"]` 替换为 `md5(uuid_value)` 结果的前 16 位十六进制字符。这是一种单向指纹，并非真正的 UUID —— 下游系统必须能够接受该字段为 16 位十六进制字符串。
- 同时输出到 stdout 与 `webhook.log`（在工作目录下生成）。所有错误分支都会把原始请求体完整写入日志，因此日志中可能包含敏感 payload 数据。
- 使用单线程的 `HTTPServer`，请求串行处理。如果转发延迟重要，请切换为 `ThreadingHTTPServer`，而不要引入异步框架。

配置直接在源文件中修改（`LISTEN_HOST`、`LISTEN_PORT`、`FORWARD_URL`、`FORWARD_TIMEOUT`）。目前没有 CLI 参数或环境变量层 —— 未经要求请勿擅自添加。

## nvidia_h20_exporter

二进制文件以原样提交（约 11 MB，已 strip）。本仓库内没有 Go 源码、没有构建步骤、也没有可运行的测试。

从 `.service` 文件可推断出的部署流程：
1. 将 `nvidia_h20_exporter` 拷贝到目标主机的 `/usr/local/bin/`。
2. 确保存在 `nvidia-exporter` 系统用户与用户组。
3. 将 `nvidia_h20_exporter.service` 安装到 `/etc/systemd/system/`，然后执行 `systemctl daemon-reload && systemctl enable --now nvidia_h20_exporter`。
4. 抓取 `http://<host>:62742/metrics`。

该 unit 启用了较强的沙箱限制（`ProtectSystem=strict`、`MemoryDenyWriteExecute=true` 等），并通过白名单放行了 `/dev/nvidia0`–`/dev/nvidia7` 以及 `nvidiactl`、`nvidia-uvm`。如果目标主机 GPU 数量不同，需要相应调整 `DeviceAllow=` 行。

unit 中传入的参数：`--web.listen-address=:62742 --web.telemetry-path=/metrics`。其他支持的参数需要在带 GPU 的主机上运行二进制的 `--help` 才能确认。
