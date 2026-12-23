# Huiyicc

后端依赖的 SDK 代码副本。放在仓库里,克隆下来就能编译,不需要另外去找 `github.com/Huiyicc/claudecode` 这个模块。

## 来源

- 模块 `github.com/Huiyicc/claudecode`,取自提交 `1cad458`。
- 只收录后端(`backend/`)编译和测试实际用到的 19 个包,由 `go mod vendor` 挑选,文件与上游逐个一致;
  不含测试文件,也不含模块里的其余部分(命令行、Web 界面、TUI、示例等)。

## 结构

```
claudecode/          # 对应模块根目录
├── go.mod           # 原样拷贝
├── go.sum           # 原样拷贝
└── sdk/             # 被用到的包:auth background compact config frontmatter hooks instructions llm
                    #             media message permission plan query runtimeenv sandbox shell storage tasks tools
```

直接被 `backend/internal/api/agent.go` 引用的是 `llm`、`message`、`query`、`runtimeenv`、`tools` 这五个,
其余是它们带出来的依赖。

## 后端怎么用它

`backend/go.mod` 里有一行:

```
replace github.com/Huiyicc/claudecode => ../Huiyicc/claudecode
```

代码里的 import 路径不变。

## 更新

上游有改动时:

1. 把 `backend/go.mod` 里的 `replace` 临时指向上游目录;
2. 在 `backend/` 下执行 `go mod vendor -o <临时目录>`;
3. 用其中的 `github.com/Huiyicc/claudecode/sdk/` 覆盖这里的 `claudecode/sdk/`,再拷贝上游的 `go.mod`、`go.sum`;
4. 把 `replace` 改回 `../Huiyicc/claudecode`,在 `backend/` 下跑一遍 `go build ./... && go test ./...`。
