#!/usr/bin/env bash
# 运行演示宿主:一个普通的 SWT 窗口 + 插件。
#
# 用法:
#   bash demo.sh [--lib <jar目录>] [--home <数据目录>] [--engine jxbrowser|swt] [--auto | --check | --drag] [--floating] [--shots <截图目录>] [--heavy-host] [--plain-ball]
#
#   --lib     JxBrowser 与 SWT 的 jar 所在目录,默认 plugin/lib(必须是宿主同版本的 jar)
#   --home    插件数据目录,默认 ~/.fund-analysis-plugin
#   --engine  jxbrowser = 真实插件(自建引擎,需要许可密钥:环境变量 FUND_JXBROWSER_LICENSE)
#             swt       = 用 SWT 自带的 WebView2 承载页面,没有 JxBrowser 许可也能体验完整流程
#   --check   自动验证一遍并把每步结果打印出来:只调用插件接口,不动鼠标键盘
#   --auto    在 --check 的基础上用真实的鼠标键盘事件操作(拖动、右键菜单、单击、打字、弹出对话框),
#             最后按 Alt+F4 关闭演示窗口;期间接管鼠标键盘约两分钟,请勿操作
#   --drag    只测拖动悬浮圆的流畅度(合成拖动,不动鼠标键盘):打印窗口位置更新频率、挪动请求最长等待、
#             停手后的追平时间和屏幕上的拖影,测完退出;可与 --heavy-host、--plain-ball 组合对比
#   --heavy-host 模拟界面很重的主程序(内容区每画一遍要 20ms,像大画布、图谱那样):用来对比拖动是否流畅
#   --plain-ball 关掉悬浮圆的分层窗口(对应 PluginOptions 的 layeredBall(false)),用来对比或排查
#   --floating 不嵌入宿主窗口,改用贴着宿主移动的无边框独立窗口(对应 PluginOptions 的 embedInHost(false))
#   --shots   自动验证各步骤的截图目录(配合 --check / --auto)
set -euo pipefail
SELF="$(cd "$(dirname "$0")" && pwd)/$(basename "$0")" # 先记下自己的绝对路径:切到脚本目录后,相对路径的 $0 就失效了
cd "$(dirname "$0")"

LIB=lib
ARGS=()
while [[ $# -gt 0 ]]; do
  case "$1" in
    --lib) LIB="$2"; shift 2 ;;
    -h|--help) sed -n '2,19p' "$SELF"; exit 0 ;;
    *) ARGS+=("$1"); shift ;;
  esac
done

JAR=dist/fund-analysis-plugin.jar
PENDING_JAR=dist/fund-analysis-plugin.new.jar
[[ -f "$JAR" ]] || { echo "找不到 $JAR,请先运行 bash build.sh --lib <主程序lib目录>"; exit 1; }
if [[ -f "$PENDING_JAR" && "$PENDING_JAR" -nt "$JAR" ]]; then
  # 上次构建时正式包被占用,更新的包写到了旁边
  echo "提示: 正式包 $JAR 被占用、没能替换,本次运行更新的 $PENDING_JAR"
  echo "      关闭占用它的程序后重新运行 bash build.sh,即可写回原文件名"
  JAR="$PENDING_JAR"
fi

case "$(uname -s)" in
  MINGW*|MSYS*|CYGWIN*) SEP=';'; to_cp() { cygpath -m "$1"; } ;;
  *) SEP=':'; to_cp() { printf '%s' "$1"; } ;;
esac

# 从 jar 的临时副本启动:运行中的演示不会占用 dist 里的包,演示开着也能重新构建
RUN_ROOT="${TMPDIR:-/tmp}/fund-analysis-demo"
RUN_DIR="$RUN_ROOT/$$"
mkdir -p "$RUN_DIR"
# 清理以前留下的副本。仍被运行中的演示打开着的副本系统不让删,会原样留下、留到下次
for dir in "$RUN_ROOT"/*/; do
  [[ "$dir" == "$RUN_DIR/" ]] && continue
  rm -rf "$dir" 2>/dev/null || true
done
cp "$JAR" "$RUN_DIR/fund-analysis-plugin.jar"
CP="$(to_cp "$RUN_DIR/fund-analysis-plugin.jar")"
for pattern in 'jxbrowser-[0-9]*.jar' 'jxbrowser-swt-[0-9]*.jar' 'jxbrowser-win64-[0-9]*.jar' 'org.eclipse.swt.win32.win32.x86_64-[0-9]*.jar'; do
  for jar_file in "$LIB"/$pattern; do
    if [[ -f "$jar_file" ]]; then CP="$CP$SEP$(to_cp "$jar_file")"; fi
  done
done
echo "classpath: $CP"

# classpath 经参数文件传给 java:Git Bash 会改写命令行里带分号/盘符的参数,直接传会得到乱码路径。
# 参数文件放在这次的临时目录里,不在脚本所在目录留东西
ARGS_FILE="$RUN_DIR/demo.args"
printf -- '-Dfile.encoding=UTF-8\n-Dstdout.encoding=UTF-8\n-cp "%s"\ncom.fundanalysis.plugin.demo.FundAnalysisDemo\n' "$CP" > "$ARGS_FILE"
java @"$ARGS_FILE" "${ARGS[@]}"
