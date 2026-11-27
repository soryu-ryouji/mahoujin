#!/usr/bin/env bash
set -euo pipefail

if [[ $# -ne 1 || -z "$1" ]]; then
    echo "用法：$0 <产物输出路径>" >&2
    exit 2
fi

PROJECT_ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
WEB_DIR="$PROJECT_ROOT/web"
SERVER_DIR="$PROJECT_ROOT/server"
CLIENT_DIR="$PROJECT_ROOT/client"

mkdir -p -- "$1"
OUTPUT_DIR="$(cd -- "$1" && pwd -P)"
WEB_OUTPUT="$OUTPUT_DIR/web"

if [[ "$OUTPUT_DIR" == "/" || "$OUTPUT_DIR" == "$PROJECT_ROOT" || "$OUTPUT_DIR" == "$WEB_DIR" || "$OUTPUT_DIR" == "$WEB_DIR"/* ]]; then
    echo "输出路径不能是文件系统根目录、项目根目录、web 目录或其子目录。" >&2
    exit 2
fi

for command_name in npm go; do
    if ! command -v "$command_name" >/dev/null 2>&1; then
        echo "未找到构建依赖：$command_name" >&2
        exit 1
    fi
done

echo "==> 安装前端依赖"
npm --prefix "$WEB_DIR" ci

echo "==> 构建前端"
npm --prefix "$WEB_DIR" run build

rm -rf -- "$WEB_OUTPUT"
cp -R "$WEB_DIR/dist" "$WEB_OUTPUT"

echo "==> 构建 Server"
(
    cd "$SERVER_DIR"
    CGO_ENABLED=0 go build -trimpath -o "$OUTPUT_DIR/mahoujin" ./cmd/server
)
(
    cd "$CLIENT_DIR"
    CGO_ENABLED=0 go build -trimpath -o "$OUTPUT_DIR/mahoujin-client" ./cmd/mahoujin-client
)
cp "$CLIENT_DIR/mahoujin-client.example.toml" "$OUTPUT_DIR/mahoujin-client.example.toml"
cp "$SERVER_DIR/mahoujin.example.toml" "$OUTPUT_DIR/mahoujin.example.toml"

printf '\n构建完成：%s\nMahoujin：%s\nClient：%s\nServer 配置样例：%s\nClient 配置样例：%s\n前端目录：%s\n' \
    "$OUTPUT_DIR" "$OUTPUT_DIR/mahoujin" "$OUTPUT_DIR/mahoujin-client" \
    "$OUTPUT_DIR/mahoujin.example.toml" "$OUTPUT_DIR/mahoujin-client.example.toml" "$WEB_OUTPUT"
printf '注意：mahoujin.toml / mahoujin-client.toml（实际配置）不会被修改\n'
