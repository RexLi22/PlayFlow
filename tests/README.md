# PlayFlow 后端测试

在仓库根目录执行

```sh
go -C backend test "-overlay=../tests/overlay.json" -count=1 ./...
```

测试保存在此目录。Go 在编译测试时按 `overlay.json` 将文件映射到对应的包，保留对包内函数的测试。直接在 `backend` 下执行 `go test ./...` 不会加载这些外置测试。

新增测试文件时，在 `Replace` 中添加一项。两侧路径均相对于 `backend/`，左侧填写包内的虚拟文件路径，右侧填写测试文件的实际路径。
