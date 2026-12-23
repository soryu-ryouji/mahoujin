#!/usr/bin/env python3
"""Optional Mahoujin command-line client. Python standard library only."""

from __future__ import annotations

import argparse
import base64
import json
import os
import shutil
import sys
import time
import uuid
from pathlib import Path
from typing import Any
from urllib.error import HTTPError, URLError
from urllib.parse import quote, urlencode, urlsplit
from urllib.request import HTTPRedirectHandler, Request, build_opener

TERMINAL_STATES = {"succeeded", "failed", "cancelled"}

# 与 Server 的 /api/v1/files 上限保持一致；内联 data URL 也走同一上限。
MAX_INLINE_FILE_BYTES = 16 << 20
MEDIA_TYPES = {
    ".wav": "audio/wav", ".mp3": "audio/mpeg", ".flac": "audio/flac",
    ".ogg": "audio/ogg", ".opus": "audio/opus", ".m4a": "audio/mp4",
    ".png": "image/png",
    ".jpg": "image/jpeg",
    ".jpeg": "image/jpeg",
    ".webp": "image/webp",
    ".gif": "image/gif",
}


class MahoujinError(RuntimeError):
    pass


class NoRedirect(HTTPRedirectHandler):
    """Never carry a credential or task body to a redirect target."""

    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


def print_json(value: Any) -> None:
    print(json.dumps(value, ensure_ascii=False, indent=2))


def read_input(path: str | None, inline: str | None) -> dict[str, Any]:
    if path and inline:
        raise MahoujinError("--input 与 --input-json 不能同时使用")
    try:
        if inline is not None:
            value = json.loads(inline)
        elif path == "-":
            value = json.load(sys.stdin)
        elif path:
            with open(path, "r", encoding="utf-8") as handle:
                value = json.load(handle)
        else:
            value = {}
    except (OSError, json.JSONDecodeError) as error:
        raise MahoujinError(f"读取 input JSON 失败：{error}") from error
    if not isinstance(value, dict):
        raise MahoujinError("input 必须是 JSON 对象，不能是数组、字符串或 null")
    return value


def file_data_url(path: str) -> str:
    """把本地文件读成 data URL；Server 会在创建任务时把它落成 file:<id>。"""
    source = Path(path).expanduser()
    if not source.is_file():
        raise MahoujinError(f"文件不存在：{source}")
    data = source.read_bytes()
    if not data:
        raise MahoujinError(f"文件为空：{source}")
    if len(data) > MAX_INLINE_FILE_BYTES:
        raise MahoujinError(
            f"文件 {source.name} 超过 16 MiB，请先压缩"
        )
    media_type = MEDIA_TYPES.get(source.suffix.lower(), "application/octet-stream")
    return f"data:{media_type};base64,{base64.b64encode(data).decode('ascii')}"


class Mahoujin:
    def __init__(self, server: str, token: str, request_timeout: float = 30) -> None:
        parsed = urlsplit(server)
        if parsed.scheme not in {"http", "https"} or not parsed.hostname or parsed.query or parsed.fragment:
            raise MahoujinError("MAHOUJIN_URL 必须是有效的 HTTP(S) 地址")
        if parsed.username is not None or parsed.password is not None:
            raise MahoujinError("不要在 Server URL 中嵌入用户名或密码")
        token = token.strip()
        if not token or not token.isascii() or not token.isprintable() or " " in token:
            raise MahoujinError("请在本机 MAHOUJIN_API_TOKEN 中设置有效的个人令牌")
        self.server = server.rstrip("/")
        self.token = token
        self.request_timeout = request_timeout
        self.opener = build_opener(NoRedirect())

    @staticmethod
    def _http_error(error: HTTPError) -> MahoujinError:
        if 300 <= error.code < 400:
            return MahoujinError("拒绝跟随重定向，请核对可信的 Mahoujin 服务地址")
        if error.code == 401:
            return MahoujinError("HTTP 401 个人令牌无效，或账户已过期、停用。请核对 MAHOUJIN_API_TOKEN")
        if error.code == 403:
            return MahoujinError("HTTP 403 当前账户无权执行此操作")
        try:
            payload = json.loads(error.read().decode("utf-8", errors="replace"))
            detail = payload.get("error", {})
            code = detail.get("code", f"HTTP_{error.code}")
            message = detail.get("message", error.reason)
        except (json.JSONDecodeError, AttributeError):
            code = f"HTTP_{error.code}"
            message = error.reason
        return MahoujinError(f"HTTP {error.code} {code}: {message}")

    def request(
        self,
        method: str,
        path: str,
        payload: Any | None = None,
        idempotency_key: str | None = None,
    ) -> Any:
        headers = {
            "Authorization": f"Bearer {self.token}",
            "Accept": "application/json",
            "User-Agent": "mahoujin-cli/1",
        }
        data = None
        if payload is not None:
            data = json.dumps(payload, ensure_ascii=False, separators=(",", ":")).encode("utf-8")
            headers["Content-Type"] = "application/json"
        if idempotency_key:
            headers["Idempotency-Key"] = idempotency_key
        request = Request(self.server + path, data=data, headers=headers, method=method)
        try:
            with self.opener.open(request, timeout=self.request_timeout) as response:
                content = response.read()
        except HTTPError as error:
            with error:
                raise self._http_error(error) from error
        except (URLError, TimeoutError, OSError) as error:
            raise MahoujinError(
                f"无法完成 Mahoujin 请求：{error}。若这是任务提交，重试时必须沿用同一个 Idempotency-Key"
            ) from error
        if not content:
            return None
        try:
            return json.loads(content.decode("utf-8"))
        except (UnicodeDecodeError, json.JSONDecodeError) as error:
            raise MahoujinError(f"Server 返回了无效 JSON：{error}") from error

    def create_job(
        self, pipeline: str, input_object: dict[str, Any], max_attempts: int, key: str, revision: str | None = None
    ) -> dict[str, Any]:
        payload = {"pipeline": pipeline, "input": input_object, "maxAttempts": max_attempts}
        if revision:
            payload["pipelineRevision"] = revision
        return self.request("POST", "/api/v1/jobs", payload, key)

    def get_job(self, job_id: str, wait_seconds: int = 0) -> dict[str, Any]:
        path = "/api/v1/jobs/" + quote(job_id, safe="")
        if wait_seconds > 0:
            path += "?" + urlencode({"wait": int(wait_seconds)})
        return self.request("GET", path)

    def cancel_job(self, job_id: str) -> dict[str, Any]:
        return self.request("POST", "/api/v1/jobs/" + quote(job_id, safe="") + "/cancel")

    def _artifact_url(self, value: str) -> str:
        parsed = urlsplit(value)
        if parsed.scheme or parsed.netloc:
            raise MahoujinError("只允许使用当前 Server 的相对产物路径")
        if not value.startswith("/"):
            value = "/" + value
        return self.server + value

    def download_artifact(
        self, artifact: dict[str, Any], target: Path, force: bool = False
    ) -> dict[str, Any]:
        url = self._artifact_url(str(artifact.get("url", "")))
        request = Request(
            url,
            headers={
                "Authorization": f"Bearer {self.token}",
                "User-Agent": "mahoujin-cli/1",
            },
            method="GET",
        )
        partial = target.with_name(target.name + "." + uuid.uuid4().hex + ".part")
        written = 0
        try:
            with self.opener.open(request, timeout=self.request_timeout) as response:
                with open(partial, "xb") as handle:
                    while True:
                        chunk = response.read(1024 * 1024)
                        if not chunk:
                            break
                        handle.write(chunk)
                        written += len(chunk)
            expected = artifact.get("size")
            if expected is not None and written != int(expected):
                raise MahoujinError(f"产物大小不匹配：{artifact.get('name')}，实际 {written}，应为 {expected}")
            if target.exists() and not force:
                raise MahoujinError(f"目标文件已存在：{target}")
            # Replace only after the complete file has been received and checked.
            partial.replace(target)
        except HTTPError as error:
            with error:
                raise self._http_error(error) from error
        except (URLError, TimeoutError, OSError) as error:
            raise MahoujinError(f"下载产物失败：{error}") from error
        finally:
            # Only the unique partial file created by this call can be removed.
            if partial.exists():
                partial.unlink()
        return {
            "id": artifact.get("id"),
            "name": artifact.get("name"),
            "path": str(target.resolve()),
            "size": written,
            "mediaType": artifact.get("mediaType"),
        }


def wait_for_job(
    client: Mahoujin, job_id: str, interval: float = 5, timeout: float = 1800
) -> dict[str, Any]:
    started = time.monotonic()
    previous = None
    wait_seconds = max(1, min(5, int(round(interval)))) if interval >= 1 else 1
    while True:
        remaining = timeout - (time.monotonic() - started)
        if remaining <= 0:
            raise MahoujinError(
                f"等待任务 {job_id} 超时；这不代表远端失败或已取消。请稍后查询，不要重复提交"
            )
        call_started = time.monotonic()
        job = client.get_job(job_id, wait_seconds=min(wait_seconds, max(1, int(remaining))))
        status = job.get("status", "")
        if status != previous:
            print(f"任务 {job_id}：{status}", file=sys.stderr)
            previous = status
        if status in TERMINAL_STATES:
            return job
        elapsed = time.monotonic() - started
        if elapsed >= timeout:
            raise MahoujinError(
                f"等待任务 {job_id} 超时；这不代表远端失败或已取消。请稍后查询，不要重复提交"
            )
        # 服务端支持长轮询时这次请求已经等了 wait_seconds；旧服务端会立即返回，
        # 这时退化为按 interval 轮询，避免空转。
        if time.monotonic() - call_started < 0.5:
            time.sleep(min(interval, max(0.1, timeout - elapsed)))


def download_job(
    client: Mahoujin, job_id: str, output_directory: str, force: bool = False
) -> list[dict[str, Any]]:
    job = client.get_job(job_id)
    if job.get("status") != "succeeded":
        raise MahoujinError(f"任务状态为 {job.get('status')}，只有 succeeded 才能下载")
    artifacts = job.get("artifacts") or []
    if not artifacts:
        raise MahoujinError("任务成功但没有产物")
    output = Path(output_directory).expanduser().resolve()
    output.mkdir(parents=True, exist_ok=True)

    planned: list[tuple[dict[str, Any], Path]] = []
    seen: set[str] = set()
    for index, artifact in enumerate(artifacts):
        name = Path(str(artifact.get("name") or f"artifact-{index + 1}")).name
        target = output / name
        normalized = os.path.normcase(str(target))
        if normalized in seen:
            raise MahoujinError(f"多个产物使用了同一个文件名：{name}")
        seen.add(normalized)
        if target.exists() and not force:
            raise MahoujinError(f"目标文件已存在：{target}；确认覆盖时使用 --force")
        planned.append((artifact, target))

    downloaded = []
    for artifact, target in planned:
        if force and target.exists() and not target.is_file():
            raise MahoujinError(f"目标不是文件，拒绝覆盖：{target}")
        downloaded.append(client.download_artifact(artifact, target, force))
    return downloaded


def add_submit_options(parser: argparse.ArgumentParser) -> None:
    parser.add_argument("--pipeline", required=True, help="已存在的 Mahoujin 管线名称")
    source = parser.add_mutually_exclusive_group()
    source.add_argument("--input", help="UTF-8 input JSON 文件；- 表示 stdin")
    source.add_argument("--input-json", help="直接提供 input JSON 对象")
    parser.add_argument("--revision", help="只接受发现时的管线 revision")
    parser.add_argument("--audio", help="参考音频路径")
    parser.add_argument("--audio-field", default="audio", help="参考音频的字段名")
    parser.add_argument("--image", help="参考图路径；自动转成 data URL 写进 input")
    parser.add_argument("--image-field", default="image", help="参考图写入的字段名，默认 image")
    parser.add_argument("--title", help="写入 input.title；产物文件名会跟着变")
    parser.add_argument("--max-attempts", type=int, default=1, choices=range(1, 6))
    parser.add_argument("--idempotency-key", help="网络重试时沿用原键；新任务不要复用旧键")


def add_wait_options(parser: argparse.ArgumentParser) -> None:
    parser.add_argument("--interval", type=float, default=5, help="轮询秒数，默认 5")
    parser.add_argument("--timeout", type=float, default=1800, help="本地等待超时秒数，默认 1800")


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(description="通过 Mahoujin 中心 API 提交任务和下载产物")
    parser.add_argument("--server", default=os.environ.get("MAHOUJIN_URL", ""), help="可信的服务根地址，默认读取 MAHOUJIN_URL")
    parser.add_argument("--request-timeout", type=float, default=30)
    commands = parser.add_subparsers(dest="command", required=True)

    commands.add_parser("me", help="查看当前账户和角色")
    commands.add_parser("summary", help="查看中心概况")

    commands.add_parser("providers", help="列出执行后端与能力")
    pipelines = commands.add_parser("pipelines", help="列出管线")
    pipelines.add_argument("--kind")
    pipelines.add_argument("--provider")

    nodes = commands.add_parser("nodes", help="列出节点（仅管理员）")
    nodes.add_argument("--pipeline", help="只显示声明支持该管线的节点")

    jobs = commands.add_parser("jobs", help="列出当前账户的任务")
    jobs.add_argument("--status", choices=["queued", "running", "succeeded", "failed", "cancelled"])
    jobs.add_argument("--limit", type=int, default=100)

    get = commands.add_parser("get", help="查询任务")
    get.add_argument("job_id")

    submit = commands.add_parser("submit", help="提交任务，不等待")
    add_submit_options(submit)

    wait = commands.add_parser("wait", help="等待任务进入终态")
    wait.add_argument("job_id")
    add_wait_options(wait)

    download = commands.add_parser("download", help="下载成功任务的全部产物")
    download.add_argument("job_id")
    download.add_argument("--output-dir", default="./mahoujin-output")
    download.add_argument("--force", action="store_true", help="明确覆盖已有文件")

    cancel = commands.add_parser("cancel", help="取消指定任务")
    cancel.add_argument("job_id")

    generate = commands.add_parser("generate", help="提交、等待并下载")
    add_submit_options(generate)
    add_wait_options(generate)
    generate.add_argument("--output-dir", default="./mahoujin-output")
    generate.add_argument("--force", action="store_true", help="明确覆盖已有文件")
    return parser


def main(arguments: list[str] | None = None) -> int:
    # Keep JSON and Chinese diagnostics readable in redirected Windows output.
    for stream in (sys.stdin, sys.stdout, sys.stderr):
        if hasattr(stream, "reconfigure"):
            stream.reconfigure(encoding="utf-8", errors="replace")
    parser = build_parser()
    args = parser.parse_args(arguments)
    if args.request_timeout <= 0:
        parser.error("--request-timeout 必须大于 0")
    try:
        client = Mahoujin(
            args.server, os.environ.get("MAHOUJIN_API_TOKEN", ""), args.request_timeout
        )

        if args.command == "me":
            print_json(client.request("GET", "/api/v1/me"))
        elif args.command == "summary":
            print_json(client.request("GET", "/api/v1/summary"))
        elif args.command == "providers":
            print_json(client.request("GET", "/api/v1/providers"))
        elif args.command == "pipelines":
            result = client.request("GET", "/api/v1/pipelines")
            items = result.get("items", [])
            if args.kind:
                items = [item for item in items if item.get("kind") == args.kind]
            if args.provider:
                items = [item for item in items if item.get("provider") == args.provider]
            print_json({"items": items})
        elif args.command == "nodes":
            result = client.request("GET", "/api/v1/nodes")
            items = result.get("items", [])
            if args.pipeline:
                items = [item for item in items if args.pipeline in (item.get("pipelines") or [])]
            print_json({"items": items})
        elif args.command == "jobs":
            query = {"mine": "true", "limit": args.limit}
            if args.status:
                query["status"] = args.status
            print_json(client.request("GET", "/api/v1/jobs?" + urlencode(query)))
        elif args.command == "get":
            print_json(client.get_job(args.job_id))
        elif args.command == "cancel":
            print_json(client.cancel_job(args.job_id))
        elif args.command in {"submit", "generate"}:
            key = args.idempotency_key or "mahoujin-" + uuid.uuid4().hex
            if len(key) > 128:
                raise MahoujinError("Idempotency-Key 不能超过 128 个字符")
            input_object = read_input(args.input, args.input_json)
            if args.audio:
                input_object[args.audio_field] = file_data_url(args.audio)
            if getattr(args, "image", None):
                input_object[args.image_field] = file_data_url(args.image)
            if getattr(args, "title", None):
                input_object["title"] = args.title
            print(f"Idempotency-Key: {key}", file=sys.stderr)
            job = client.create_job(args.pipeline, input_object, args.max_attempts, key, args.revision)
            if args.command == "submit":
                print_json(job)
                return 0
            print(f"任务 ID：{job['id']}", file=sys.stderr)
            job = wait_for_job(client, job["id"], args.interval, args.timeout)
            if job.get("status") != "succeeded":
                print_json({"job": job})
                return 3
            files = download_job(client, job["id"], args.output_dir, args.force)
            print_json({"job": job, "files": files})
        elif args.command == "wait":
            if args.interval <= 0 or args.timeout <= 0:
                raise MahoujinError("--interval 和 --timeout 必须大于 0")
            job = wait_for_job(client, args.job_id, args.interval, args.timeout)
            print_json(job)
            return 0 if job.get("status") == "succeeded" else 3
        elif args.command == "download":
            print_json({"files": download_job(client, args.job_id, args.output_dir, args.force)})
        return 0
    except MahoujinError as error:
        print(f"错误：{error}", file=sys.stderr)
        return 1
    except KeyboardInterrupt:
        print("本地等待已中断；远端任务可能仍在运行，请用任务 ID 查询", file=sys.stderr)
        return 130


if __name__ == "__main__":
    sys.exit(main())
