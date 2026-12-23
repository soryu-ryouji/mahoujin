#!/usr/bin/env python3
"""Local contract tests for mahoujin.py; no real generation service is used."""

from __future__ import annotations

import contextlib
import importlib.util
import io
import json
import os
import tempfile
import threading
import unittest
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.parse import parse_qs, urlsplit

SCRIPT = Path(__file__).with_name("mahoujin.py")
SPEC = importlib.util.spec_from_file_location("mahoujin_skill", SCRIPT)
mahoujin = importlib.util.module_from_spec(SPEC)
assert SPEC and SPEC.loader
SPEC.loader.exec_module(mahoujin)


class MockState:
    def __init__(self) -> None:
        self.jobs: dict[str, dict] = {}
        self.polls = 0
        self.submissions = 0
        self.last_key = ""
        self.last_wait = ""
        self.redirect_followed = False


class MockHandler(BaseHTTPRequestHandler):
    def log_message(self, *_args) -> None:
        return

    @property
    def state(self) -> MockState:
        return self.server.state

    def send_json(self, value, status=200) -> None:
        body = json.dumps(value).encode("utf-8")
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def authorized(self) -> bool:
        if self.headers.get("Authorization") == "Bearer test-token":
            return True
        self.send_json({"error": {"code": "unauthorized", "message": "missing token"}}, 401)
        return False

    def do_GET(self) -> None:
        if self.path == "/redirect-target":
            self.state.redirect_followed = True
            self.send_json({})
            return
        if not self.authorized():
            return
        path = self.path.split("?", 1)[0]
        if "wait=" in self.path:
            self.state.last_wait = self.path.split("wait=", 1)[1]
        if path == "/api/v1/me":
            self.send_json({"id": "user-a", "username": "Alice", "role": "user"})
            return
        if path == "/api/v1/jobs":
            query = parse_qs(urlsplit(self.path).query)
            if query.get("mine") != ["true"]:
                self.send_json({"error": {"message": "missing mine filter"}}, 400)
                return
            self.send_json({"items": list(self.state.jobs.values())})
            return
        if path == "/api/v1/redirect":
            self.send_response(302)
            self.send_header("Location", "/redirect-target")
            self.end_headers()
            return
        if path == "/api/v1/summary":
            self.send_json({"nodes": {"total": 1}, "jobs": {"queued": 0}})
            return
        if path == "/api/v1/providers":
            self.send_json({"items": [{"id": "http-job", "target": "slots"}]})
            return
        if path == "/api/v1/pipelines":
            voice = {"kind": "audio", "provider": "http-job", "name": "voice", "description": "提供 text，返回 MP3"}
            voice.update(onlineResources=1, resources=[{"clientId": "a"}])
            self.send_json({"items": [{"name": "comfyui-stable-audio-sfx", "kind": "audio", "provider": "comfyui"}, voice]})
            return
        if path == "/api/v1/nodes":
            self.send_json({"error": {"code": "forbidden", "message": "admin only"}}, 403)
            return
        if path == "/api/v1/artifacts/artifact-a/content":
            body = b"mp3-data"
            self.send_response(200)
            self.send_header("Content-Type", "audio/mpeg")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)
            return
        if path.startswith("/api/v1/jobs/"):
            job_id = path.rsplit("/", 1)[-1]
            job = self.state.jobs.get(job_id)
            if not job:
                self.send_json({"error": {"code": "not_found", "message": "missing"}}, 404)
                return
            self.state.polls += 1
            if job["input"].get("fail"):
                job["status"] = "failed"
                job["error"] = "mock failure"
            elif self.state.polls >= 2:
                job["status"] = "succeeded"
                job["artifacts"] = [{
                    "id": "artifact-a",
                    "jobId": job_id,
                    "name": "sfx-test.mp3",
                    "mediaType": "audio/mpeg",
                    "size": len(b"mp3-data"),
                    "url": "/api/v1/artifacts/artifact-a/content",
                }]
            else:
                job["status"] = "running"
            self.send_json(job)
            return
        self.send_json({"error": {"code": "not_found", "message": path}}, 404)

    def do_POST(self) -> None:
        if not self.authorized():
            return
        if self.path == "/api/v1/jobs":
            length = int(self.headers.get("Content-Length", "0"))
            payload = json.loads(self.rfile.read(length))
            key = self.headers.get("Idempotency-Key", "")
            self.state.last_key = key
            for job in self.state.jobs.values():
                if job["idempotencyKey"] == key:
                    self.send_json(job)
                    return
            self.state.submissions += 1
            job = {
                "id": "job-test",
                "idempotencyKey": key,
                "pipeline": payload["pipeline"],
                "input": payload["input"],
                "pipelineRevision": payload.get("pipelineRevision"),
                "status": "queued",
                "maxAttempts": payload["maxAttempts"],
                "artifacts": [],
            }
            self.state.jobs[job["id"]] = job
            self.send_json(job, 202)
            return
        if self.path == "/api/v1/jobs/job-test/cancel":
            job = self.state.jobs["job-test"]
            job["status"] = "cancelled"
            self.send_json(job)
            return
        self.send_json({"error": {"code": "not_found", "message": path}}, 404)


class MahoujinCliTest(unittest.TestCase):
    def setUp(self) -> None:
        self.server = ThreadingHTTPServer(("127.0.0.1", 0), MockHandler)
        self.server.state = MockState()
        self.thread = threading.Thread(target=self.server.serve_forever, daemon=True)
        self.thread.start()
        self.url = f"http://127.0.0.1:{self.server.server_port}"
        self.old_token = os.environ.get("MAHOUJIN_API_TOKEN")
        os.environ["MAHOUJIN_API_TOKEN"] = "test-token"
        self.temp = tempfile.TemporaryDirectory(prefix=".test-", dir=Path(__file__).parent)
        self.output = Path(self.temp.name) / "output"

    def tearDown(self) -> None:
        self.server.shutdown()
        self.server.server_close()
        self.thread.join(timeout=2)
        self.temp.cleanup()
        if self.old_token is None:
            os.environ.pop("MAHOUJIN_API_TOKEN", None)
        else:
            os.environ["MAHOUJIN_API_TOKEN"] = self.old_token

    def run_cli(self, *arguments):
        stdout = io.StringIO()
        stderr = io.StringIO()
        with contextlib.redirect_stdout(stdout), contextlib.redirect_stderr(stderr):
            code = mahoujin.main(["--server", self.url, *arguments])
        return code, stdout.getvalue(), stderr.getvalue()

    def test_personal_token_and_permissions(self) -> None:
        code, out, err = self.run_cli("me")
        self.assertEqual(code, 0, err)
        self.assertEqual(json.loads(out)["username"], "Alice")
        self.assertNotIn("test-token", out + err)
        code, out, err = self.run_cli("jobs", "--status", "running")
        self.assertEqual(code, 0, err)
        self.assertEqual(json.loads(out)["items"], [])
        code, out, err = self.run_cli("nodes")
        self.assertEqual(code, 1)
        self.assertIn("403", err)
        os.environ["MAHOUJIN_API_TOKEN"] = "revoked-credential"
        code, out, err = self.run_cli("me")
        self.assertEqual(code, 1)
        self.assertIn("401", err)
        self.assertNotIn("revoked-credential", out + err)
        del os.environ["MAHOUJIN_API_TOKEN"]
        code, out, err = self.run_cli("me")
        self.assertEqual(code, 1)
        self.assertIn("MAHOUJIN_API_TOKEN", err)

    def test_no_redirects_for_authenticated_requests_or_downloads(self) -> None:
        client = mahoujin.Mahoujin(self.url, "test-token")
        with self.assertRaisesRegex(mahoujin.MahoujinError, "重定向"):
            client.request("GET", "/api/v1/redirect")
        with self.assertRaisesRegex(mahoujin.MahoujinError, "重定向"):
            client.download_artifact({"url": "/api/v1/redirect"}, self.output / "bad.mp3")
        self.assertFalse(self.server.state.redirect_followed)

    def test_catalog_and_pinned_audio(self) -> None:
        code, out, _ = self.run_cli("providers")
        self.assertEqual(code, 0)
        self.assertEqual(json.loads(out)["items"][0]["target"], "slots")
        code, out, _ = self.run_cli("pipelines", "--kind", "audio")
        self.assertEqual(len(json.loads(out)["items"]), 2)
        code, out, _ = self.run_cli("pipelines", "--provider", "http-job")
        self.assertEqual(len(json.loads(out)["items"]), 1)
        voice = json.loads(out)["items"][0]
        self.assertEqual(voice["description"], "提供 text，返回 MP3")
        self.assertEqual(voice["onlineResources"], 1)
        self.assertEqual(voice["resources"][0]["clientId"], "a")
        self.assertNotIn("config", voice)
        audio = Path(self.temp.name) / "sample.wav"
        audio.write_bytes(b"RIFF")
        code, out, err = self.run_cli("submit", "--pipeline", "voice", "--audio", str(audio), "--revision", "abc")
        self.assertEqual(code, 0, err)
        job = json.loads(out)
        self.assertEqual(job["pipelineRevision"], "abc")
        self.assertEqual(job["input"]["audio"], "data:audio/wav;base64,UklGRg==")

    def test_qwen_example_uses_prompt_only_schema(self) -> None:
        example = SCRIPT.parent.parent / "examples" / "comfyui-txt2img.input.json"
        code, out, err = self.run_cli(
            "submit", "--pipeline", "comfyui-qwen-image-2-1-t2i-gguf-prompt", "--input", str(example),
        )
        self.assertEqual(code, 0, err)
        fields = json.loads(out)["input"]
        self.assertEqual(set(fields), {"prompt", "negative", "width", "height", "seed"})
        self.assertTrue(fields["prompt"])
        self.assertIsInstance(fields["seed"], int)

    def test_generate_waits_and_downloads(self) -> None:
        code, stdout, _stderr = self.run_cli(
            "generate", "--pipeline", "comfyui-stable-audio-sfx",
            "--input", str(Path(__file__).parent.parent / "examples" / "comfyui-stable-audio-sfx.input.json"),
            "--idempotency-key", "fixed-test-key", "--interval", "0.01", "--timeout", "2",
            "--output-dir", str(self.output),
        )
        self.assertEqual(code, 0)
        result = json.loads(stdout)
        self.assertEqual(result["job"]["status"], "succeeded")
        self.assertEqual(self.server.state.last_key, "fixed-test-key")
        self.assertEqual(self.server.state.submissions, 1)
        self.assertEqual((self.output / "sfx-test.mp3").read_bytes(), b"mp3-data")
        self.assertTrue(Path(result["files"][0]["path"]).is_file())
        self.assertNotEqual(self.server.state.last_wait, "")

    def test_failed_job_returns_nonzero_without_download(self) -> None:
        code, stdout, _stderr = self.run_cli(
            "generate", "--pipeline", "comfyui-stable-audio-sfx", "--input-json", '{"fail":true}',
            "--interval", "0.01", "--timeout", "2", "--output-dir", str(self.output),
        )
        self.assertEqual(code, 3)
        self.assertEqual(json.loads(stdout)["job"]["status"], "failed")
        self.assertFalse((self.output / "sfx-test.mp3").exists())

    def test_download_does_not_overwrite_by_default(self) -> None:
        self.test_generate_waits_and_downloads()
        original = self.output / "sfx-test.mp3"
        original.write_bytes(b"keep")
        code, _stdout, stderr = self.run_cli("download", "job-test", "--output-dir", str(self.output))
        self.assertEqual(code, 1)
        self.assertIn("已存在", stderr)
        self.assertEqual(original.read_bytes(), b"keep")

    def test_external_artifact_url_is_rejected(self) -> None:
        client = mahoujin.Mahoujin(self.url, "test-token")
        with self.assertRaises(mahoujin.MahoujinError):
            client.download_artifact(
                {"name": "bad.mp3", "url": "https://example.com/steal-token"}, self.output / "bad.mp3"
            )

    def test_cli_embeds_reference_image(self) -> None:
        reference = Path(self.temp.name) / "reference.png"
        reference.write_bytes(b"\x89PNG\r\n\x1a\nfake")
        for pipeline in ("comfyui-trellis2-game-3d", "comfyui-trellis2-image-to-3d"):
            with self.subTest(pipeline=pipeline):
                code, out, err = self.run_cli(
                    "submit", "--pipeline", pipeline, "--image", str(reference), "--title", "axe",
                )
                self.assertEqual(code, 0, err)
                job = json.loads(out)
                self.assertEqual(job["pipeline"], pipeline)
                self.assertEqual(set(job["input"]), {"image", "title"})
                self.assertTrue(job["input"]["image"].startswith("data:image/png;base64,"))
                self.assertEqual(job["input"]["title"], "axe")

    def test_reference_image_preserves_other_input_fields(self) -> None:
        reference = Path(self.temp.name) / "reference.png"
        reference.write_bytes(b"fake")
        code, out, err = self.run_cli(
            "submit", "--pipeline", "mock-image", "--input-json", '{"note":"keep"}', "--image", str(reference),
        )
        self.assertEqual(code, 0, err)
        self.assertEqual(json.loads(out)["input"]["note"], "keep")

    def test_file_data_url_rejects_missing_and_oversize(self) -> None:
        with self.assertRaises(mahoujin.MahoujinError):
            mahoujin.file_data_url(str(Path(self.temp.name) / "missing.png"))
        big = Path(self.temp.name) / "big.png"
        big.write_bytes(b"0" * (mahoujin.MAX_INLINE_FILE_BYTES + 1))
        with self.assertRaises(mahoujin.MahoujinError):
            mahoujin.file_data_url(str(big))


if __name__ == "__main__":
    unittest.main()
