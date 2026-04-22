#!/usr/bin/env python3
"""
Webhook 转发服务
- 校验请求体中的 UUID 字段
- 将 UUID 转换为 16 位十六进制字符串（MD5 截取前 16 位）
- 将修改后的报文转发至目标地址
"""

import hashlib
import json
import logging
import sys
from http.server import BaseHTTPRequestHandler, HTTPServer

import urllib.request
import urllib.error

# ── 配置 ────────────────────────────────────────────────────────────────────
LISTEN_HOST = "0.0.0.0"
LISTEN_PORT = 20000
FORWARD_URL = "http://10.30.32.211:24251/sendelk"
FORWARD_TIMEOUT = 10  # 秒

# ── 日志 ────────────────────────────────────────────────────────────────────
logging.basicConfig(
    level=logging.INFO,
    format="%(asctime)s [%(levelname)s] %(message)s",
    handlers=[
        logging.StreamHandler(sys.stdout),
        logging.FileHandler("webhook.log", encoding="utf-8"),
    ],
)
logger = logging.getLogger(__name__)


def uuid_to_hex16(uuid_str: str) -> str:
    """将任意 UUID/字符串转换为 16 位十六进制字符串（MD5 前 16 位）。"""
    return hashlib.md5(uuid_str.encode("utf-8")).hexdigest()[:16]


class WebhookHandler(BaseHTTPRequestHandler):
    """处理所有 POST 请求。"""

    # 屏蔽默认的 HTTP 访问日志（由自定义 logger 接管）
    def log_message(self, fmt, *args):
        pass

    def do_POST(self):
        # ── 1. 读取请求体 ────────────────────────────────────────────────
        content_length = int(self.headers.get("Content-Length", 0))
        raw_body = self.rfile.read(content_length) if content_length > 0 else b""

        client = f"{self.client_address[0]}:{self.client_address[1]}"
        logger.info("收到来自 %s 的 POST 请求，Body 长度=%d", client, len(raw_body))

        # ── 2. 解析 JSON ─────────────────────────────────────────────────
        try:
            payload = json.loads(raw_body.decode("utf-8"))
        except (json.JSONDecodeError, UnicodeDecodeError) as exc:
            logger.error(
                "JSON 解析失败：%s\n原始报文：%s",
                exc,
                raw_body.decode("utf-8", errors="replace"),
            )
            self._reply(400, "Invalid JSON")
            return

        # ── 3. 校验所有字段非空 ──────────────────────────────────────────
        raw_body_str = raw_body.decode("utf-8", errors="replace")
        empty_fields = [k for k, v in payload.items() if v is None or v == ""]
        if empty_fields:
            logger.error(
                "以下字段为空：%s，拒绝转发。\n原始报文：%s",
                ", ".join(empty_fields),
                raw_body_str,
            )
            self._reply(400, f"Empty fields: {', '.join(empty_fields)}")
            return

        uuid_value = payload.get("UUID")
        if uuid_value is None:
            logger.error(
                "UUID 字段不存在，拒绝转发。\n原始报文：%s",
                raw_body_str,
            )
            self._reply(400, "UUID field is missing")
            return

        # ── 4. UUID 转换为 16 位十六进制 ─────────────────────────────────
        hex16 = uuid_to_hex16(str(uuid_value))
        logger.info("UUID 原始值：%s  →  16 位十六进制：%s", uuid_value, hex16)
        payload["UUID"] = hex16

        # ── 5. 转发报文 ───────────────────────────────────────────────────
        forward_body = json.dumps(payload, ensure_ascii=False).encode("utf-8")
        req = urllib.request.Request(
            FORWARD_URL,
            data=forward_body,
            method="POST",
            headers={
                "Content-Type": "application/json",
                "Content-Length": str(len(forward_body)),
                "User-Agent": self.headers.get("User-Agent", "webhook-forwarder/1.0"),
            },
        )

        try:
            with urllib.request.urlopen(req, timeout=FORWARD_TIMEOUT) as resp:
                status = resp.status
                resp_body = resp.read().decode("utf-8", errors="replace")
            logger.info("转发成功，目标响应 HTTP %d：%s", status, resp_body[:200])
            self._reply(200, resp_body)
        except urllib.error.HTTPError as exc:
            logger.error(
                "转发失败，目标返回 HTTP %d：%s\n原始报文：%s",
                exc.code,
                exc.reason,
                raw_body.decode("utf-8", errors="replace"),
            )
            self._reply(502, f"Forward target error: {exc.code} {exc.reason}")
        except urllib.error.URLError as exc:
            logger.error(
                "转发请求异常：%s\n原始报文：%s",
                exc.reason,
                raw_body.decode("utf-8", errors="replace"),
            )
            self._reply(502, f"Forward request failed: {exc.reason}")

    def _reply(self, code: int, body: str):
        encoded = body.encode("utf-8")
        self.send_response(code)
        self.send_header("Content-Type", "application/json; charset=utf-8")
        self.send_header("Content-Length", str(len(encoded)))
        self.end_headers()
        self.wfile.write(encoded)


def main():
    server = HTTPServer((LISTEN_HOST, LISTEN_PORT), WebhookHandler)
    logger.info("Webhook 服务已启动，监听 %s:%d", LISTEN_HOST, LISTEN_PORT)
    logger.info("转发目标：%s", FORWARD_URL)
    try:
        server.serve_forever()
    except KeyboardInterrupt:
        logger.info("服务已停止")
        server.server_close()


if __name__ == "__main__":
    main()
