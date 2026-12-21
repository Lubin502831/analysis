#!/usr/bin/env bash
# 构建桌面插件:前端 → Go 后端(无控制台窗口)→ 插件 jar。无需 Maven,只用 javac 和 jar。
#
# 用法:
#   bash build.sh [--lib <jar目录>] [--no-bundle] [--skip-frontend] [--skip-backend]
#
#   --lib            JxBrowser 与 SWT 的 jar 所在目录。默认 plugin/lib;也可以直接指向宿主
#                    安装目录的 lib(例如 D:/MyApp/lib),构建时只读取、不复制。需要:
#                      jxbrowser-<版本>.jar  jxbrowser-swt-<版本>.jar
#                      org.eclipse.swt.win32.win32.x86_64-<版本>.jar
#   --no-bundle      不把后端程序打进 jar(需要手动放到数据目录)
#   --skip-frontend / --skip-backend   跳过对应步骤(源码没变时加快构建)
set -euo pipefail
SELF="$(cd "$(dirname "$0")" && pwd)/$(basename "$0")" # 先记下自己的绝对路径:切到脚本目录后,相对路径的 $0 就失效了
cd "$(dirname "$0")"

ROOT=..
DIST=dist
BUILD=build
BACKEND_EXE="$BUILD/backend/fund-analysis.exe"
LIB=lib
BUNDLE=1
DO_FRONTEND=1
DO_BACKEND=1

while [[ $# -gt 0 ]]; do
  case "$1" in
    --lib) LIB="$2"; shift 2 ;;
    --no-bundle) BUNDLE=0; shift ;;
    --skip-frontend) DO_FRONTEND=0; shift ;;
    --skip-backend) DO_BACKEND=0; shift ;;
    -h|--help) sed -n '2,12p' "$SELF"; exit 0 ;;
    *) echo "未知参数: $1(用 --help 查看用法)"; exit 2 ;;
  esac
done

need() { command -v "$1" >/dev/null 2>&1 || { echo "缺少命令: $1"; exit 1; }; }
need javac
need jar

# Windows 上 javac 需要 Windows 路径和分号分隔
case "$(uname -s)" in
  MINGW*|MSYS*|CYGWIN*) SEP=';'; to_cp() { cygpath -m "$1"; } ;;
  *) SEP=':'; to_cp() { printf '%s' "$1"; } ;;
esac
if [[ $DO_FRONTEND == 1 ]]; then
  echo "== 1/4 构建前端 =="
  (cd "$ROOT/frontend"
   [[ -d node_modules ]] || npm install --no-fund --no-audit
   npm run build)
fi

if [[ $DO_BACKEND == 1 ]]; then
  echo "== 2/4 构建后端(-H windowsgui:被插件拉起时不弹控制台窗口)=="
  rm -rf "$ROOT/backend/dist"
  cp -r "$ROOT/frontend/dist" "$ROOT/backend/dist"
  mkdir -p "$BUILD/backend"
  (cd "$ROOT/backend"
   CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -H windowsgui" -o "../plugin/$BACKEND_EXE" .)
fi

echo "== 3/4 编译插件 =="
CP=""
for pattern in 'jxbrowser-[0-9]*.jar' 'jxbrowser-swt-[0-9]*.jar' 'org.eclipse.swt.win32.win32.x86_64-[0-9]*.jar'; do
  for jar_file in "$LIB"/$pattern; do
    if [[ -f "$jar_file" ]]; then CP="$CP$(to_cp "$jar_file")$SEP"; fi
  done
done
[[ -n "$CP" ]] || { echo "在 $LIB 下没有找到 JxBrowser / SWT 的 jar,请用 --lib 指定宿主安装目录的 lib"; exit 1; }

rm -rf "$BUILD/classes" "$BUILD/resources"
mkdir -p "$BUILD/classes" "$BUILD/resources"
find src/main/java src/demo/java -name "*.java" > "$BUILD/sources.txt"
# classpath 经参数文件传给 javac:Git Bash 会改写命令行里带分号/盘符的参数,直接传会得到乱码路径
{
  echo "-encoding UTF-8"; echo "--release 21"; echo "-proc:none"; echo "-Xlint:all"; echo "-Werror"
  echo "-cp \"$CP\""
  echo "-d \"$(to_cp "$BUILD/classes")\""
  while read -r source; do echo "\"$(to_cp "$source")\""; done < "$BUILD/sources.txt"
} > "$BUILD/javac.args"
javac @"$BUILD/javac.args"

# jar 内置的默认配置(不含密钥)与后端程序
cp "$ROOT/backend/config.yaml" "$BUILD/resources/config.default.yaml"
if [[ $BUNDLE == 1 ]]; then
  [[ -f "$BACKEND_EXE" ]] || { echo "找不到 $BACKEND_EXE,请去掉 --skip-backend 先构建后端"; exit 1; }
  mkdir -p "$BUILD/resources/native/windows-x64"
  cp "$BACKEND_EXE" "$BUILD/resources/native/windows-x64/"
fi

cat > "$BUILD/manifest.mf" <<EOF
Manifest-Version: 1.0
Automatic-Module-Name: com.fundanalysis.plugin
Implementation-Title: fund-analysis-plugin
Main-Class: com.fundanalysis.plugin.demo.FundAnalysisDemo
EOF
mkdir -p "$DIST"
JAR="$DIST/fund-analysis-plugin.jar"
PENDING_JAR="$DIST/fund-analysis-plugin.new.jar"
JAR_FLAGS=(--create --no-compress --manifest "$BUILD/manifest.mf" -C "$BUILD/classes" . -C "$BUILD/resources" .)
# --file 必须排在 -C 前面:jar 会把出现在文件参数之后的选项当成文件名
if jar --file "$JAR" "${JAR_FLAGS[@]}" 2>/dev/null; then
  rm -f "$PENDING_JAR" # 上次没能在位的包已经转正
  PLACED=1
elif jar --file "$PENDING_JAR" "${JAR_FLAGS[@]}"; then
  # 正式包没写进去:多半是正被运行中的程序打开着(主程序,或旧方式启动的演示)。
  # jar 是先写临时文件再改名覆盖,原包不受影响。新包先写到旁边,demo.sh 会运行更新的那一个
  PLACED=0
  echo "提示: $JAR 没能替换(多半是正被运行中的程序占用)"
  echo "      新包写到了 $PENDING_JAR(demo.sh 会运行更新的那一个);关闭占用它的程序后重新构建,即可写回原文件名"
else
  echo "打包 jar 失败"
  exit 1
fi

echo "== 4/4 复制配置模板 =="
cp "$ROOT/backend/config.yaml" "$DIST/config.yaml"

if [[ $PLACED == 1 ]]; then
  echo "完成: plugin/$DIST/fund-analysis-plugin.jar"
else
  echo "完成(正式包没能替换): 新包在 plugin/$PENDING_JAR,见上面的提示"
fi
echo "  · 放进主程序 classpath,调用 FundAnalysisPlugin.attach(shell) 即可挂载(接入方法见「主程序接口文档.md」)"
echo "  · 单独体验: bash demo.sh --lib <主程序lib目录> --engine=swt"
# 旧版构建曾把后端程序单独放在 dist/backend 下;现在只内置在 jar 里
if [[ -d "$DIST/backend" ]]; then
  echo "提示: $DIST/backend 是旧版构建的遗留,确认其中的程序没有在运行后可以删除"
fi
