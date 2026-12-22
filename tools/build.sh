#!/usr/bin/env bash
set -euo pipefail

usage() {
    cat >&2 <<'EOF'
用法：build.sh <产物输出路径> [-p|--platform all|web|server|client[,..]] [--force-install]

默认构建全部组件。只更新前端：
  ./tools/build.sh ./release -p web

只更新 Go 程序：
  ./tools/build.sh ./release -p server,client

前端依赖只在 node_modules 缺失，或 package.json / package-lock.json 更新后安装；
--force-install 强制运行 npm ci。旧的 --components 仍可使用。
EOF
}

if [[ $# -lt 1 || -z "$1" ]]; then
    usage
    exit 2
fi

OUTPUT_ARG="$1"
shift
PLATFORM="all"
FORCE_INSTALL=0

while [[ $# -gt 0 ]]; do
    case "$1" in
        -p|--platform)
            if [[ $# -lt 2 || -z "$2" ]]; then
                echo "-p/--platform 需要一个值。" >&2
                usage
                exit 2
            fi
            PLATFORM="$2"
            shift 2
            ;;
        --platform=*)
            PLATFORM="${1#*=}"
            shift
            ;;
        --components)
            if [[ $# -lt 2 || -z "$2" ]]; then
                echo "--components 需要一个值。" >&2
                usage
                exit 2
            fi
            PLATFORM="$2"
            shift 2
            ;;
        --components=*)
            PLATFORM="${1#*=}"
            shift
            ;;
        --force-install)
            FORCE_INSTALL=1
            shift
            ;;
        -h|--help)
            usage
            exit 0
            ;;
        *)
            echo "未知参数：$1" >&2
            usage
            exit 2
            ;;
    esac
done

if [[ -z "$PLATFORM" ]]; then
    echo "-p/--platform 不能为空。" >&2
    exit 2
fi

BUILD_WEB=0
BUILD_SERVER=0
BUILD_CLIENT=0
IFS=',' read -r -a REQUESTED <<< "$PLATFORM"
for component in "${REQUESTED[@]}"; do
    component="$(printf '%s' "$component" | tr '[:upper:]' '[:lower:]')"
    case "$component" in
        all)
            BUILD_WEB=1
            BUILD_SERVER=1
            BUILD_CLIENT=1
            ;;
        web)
            BUILD_WEB=1
            ;;
        server)
            BUILD_SERVER=1
            ;;
        client)
            BUILD_CLIENT=1
            ;;
        *)
            echo "未知组件：$component（可选 all、web、server、client）" >&2
            exit 2
            ;;
    esac
done

PROJECT_ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
WEB_DIR="$PROJECT_ROOT/web"
SERVER_DIR="$PROJECT_ROOT/server"
CLIENT_DIR="$PROJECT_ROOT/client"

mkdir -p -- "$OUTPUT_ARG"
OUTPUT_DIR="$(cd -- "$OUTPUT_ARG" && pwd -P)"
WEB_OUTPUT="$OUTPUT_DIR/web"

if [[ "$OUTPUT_DIR" == "/" || "$OUTPUT_DIR" == "$PROJECT_ROOT" || "$OUTPUT_DIR" == "$WEB_DIR" || "$OUTPUT_DIR" == "$WEB_DIR"/* ]]; then
    echo "输出路径不能是文件系统根目录、项目根目录、web 目录或其子目录。" >&2
    exit 2
fi

if (( BUILD_WEB )) && ! command -v npm >/dev/null 2>&1; then
    echo "未找到构建依赖：npm" >&2
    exit 1
fi
if (( BUILD_SERVER || BUILD_CLIENT )) && ! command -v go >/dev/null 2>&1; then
    echo "未找到构建依赖：go" >&2
    exit 1
fi

if (( BUILD_WEB )); then
    INSTALLED_LOCK="$WEB_DIR/node_modules/.package-lock.json"
    NEEDS_INSTALL=0
    if (( FORCE_INSTALL )) || [[ ! -f "$INSTALLED_LOCK" ]]; then
        NEEDS_INSTALL=1
    elif [[ "$WEB_DIR/package.json" -nt "$INSTALLED_LOCK" || "$WEB_DIR/package-lock.json" -nt "$INSTALLED_LOCK" ]]; then
        NEEDS_INSTALL=1
    fi

    if (( NEEDS_INSTALL )); then
        echo "==> 安装前端依赖"
        npm --prefix "$WEB_DIR" ci
    else
        echo "==> 前端依赖未变化，跳过安装"
    fi

    echo "==> 构建前端"
    npm --prefix "$WEB_DIR" run build

    rm -rf -- "$WEB_OUTPUT"
    cp -R "$WEB_DIR/dist" "$WEB_OUTPUT"
fi

if (( BUILD_SERVER || BUILD_CLIENT )); then
    if (( BUILD_SERVER )); then
        echo "==> 构建 Server"
        (
            cd "$SERVER_DIR"
            CGO_ENABLED=0 go build -trimpath -o "$OUTPUT_DIR/mahoujin" ./cmd/server
        )
    fi
    if (( BUILD_CLIENT )); then
        echo "==> 构建 mahoujin-client"
        (
            cd "$CLIENT_DIR"
            CGO_ENABLED=0 go build -trimpath -o "$OUTPUT_DIR/updater" ./cmd/updater
            CGO_ENABLED=0 go build -trimpath -o "$OUTPUT_DIR/mahoujin-client" ./cmd/mahoujin-client
        )
    fi
fi

printf '\n构建完成：%s\n' "$OUTPUT_DIR"
if (( BUILD_SERVER )); then
    printf 'Mahoujin：%s\n' "$OUTPUT_DIR/mahoujin"
fi
if (( BUILD_CLIENT )); then
    printf 'Client：%s\n' "$OUTPUT_DIR/mahoujin-client"
fi
if (( BUILD_WEB )); then
    printf '前端目录：%s\n' "$WEB_OUTPUT"
fi
if (( BUILD_SERVER || BUILD_CLIENT )); then
    printf '配置文件不再随构建生成，需要时运行：\n'
    if (( BUILD_SERVER )); then
        printf '  %s init-config --comfyui <目录>  # 局域网部署，启动后缓存约 25.9 GiB\n' "$OUTPUT_DIR/mahoujin"
        printf '  %s init-config <路径>           # 仅监控\n' "$OUTPUT_DIR/mahoujin"
    fi
    if (( BUILD_CLIENT )); then
        printf '  %s init-config <路径>\n' "$OUTPUT_DIR/mahoujin-client"
    fi
    printf '注意：mahoujin.toml / mahoujin-client.toml（实际配置）不会被修改\n'
fi
