# 社区食堂配置无损改写库(NCL)

针对十二家社区食堂后台配置"改一项整个文件都是差异、注释缩进全丢"的问题,
本项目提供一个 **lossless(无损)配置读取/改写库** 和一个网页工作台。

- 格式规范见 [`docs/SPEC.md`](docs/SPEC.md)。
- 核心库在 [`ncl/`](ncl/),只依赖标准库。
- 网页服务在 [`web/`](web/) 和 [`cmd/canteen/`](cmd/canteen/),前端用 `go:embed` 打包。

## 它解决什么

普通 YAML/JSON 库解析后只保留数据,写回时重新序列化,于是历史注释、空行、
缩进、引号风格全部消失。NCL 的解析结果是一棵**具体语法树(CST)**:每个条目
都记住自己的物理行号、原始字节、引号风格、行尾(LF/CRLF)、行尾注释,每个
注释和空行都挂在归属节点上。所有改写都转成物理行区间的拼接,因此:

- 不改的内容写回**一字节不差**;
- 改一个标量只动那一行的 value 区间,键、`: ` 空格、行尾注释、缩进全保留;
- 新增行沿用所在块既有的缩进宽度、分隔符(`:`/`=`)、引号和行尾风格。

## 快速开始

```bash
go run ./cmd/canteen -addr :8080
# 浏览器打开 http://localhost:8080
```

页面上:① 粘贴配置并可校验无损往返 → ② 加若干修改 → ③ 看改写结果 →
④ 看逐行差异与"实际差异行数 vs 理论最小值" → ⑤ 默认值对照 → ⑥ 生成补丁
(后端会同时验证应用与回退都一字节不差)。

## 库 API

```go
import "canteen/ncl"

doc, _ := ncl.Parse(source)          // 解析成 CST
_ = ncl.Render(doc) == source        // 未修改时字节恒等

out, _ := ncl.SetText(source, "hours.open", "07:00")
out, _ = ncl.SetText(out, "servers", []any{"10.0.0.1"})
out, _ = ncl.DeleteText(out, "old.key",
    ncl.Options{Policy: ncl.TakeLeadingComments})
out, _ = ncl.ListInsertText(out, "servers", 0, "10.0.0.9")
out, _ = ncl.ListRemoveText(out, "servers", 2)

patch, _ := ncl.MakePatch(source, out)
applied, _ := ncl.ApplyPatch(source, patch) // == out
reverted, _ := ncl.RevertPatch(applied, patch) // == source, 字节相等

rows := ncl.CompareDefaults(explicitDoc, defaultDoc)
// explicit | explicit-equal | default | extra
```

## 注释归属规则(摘要)

1. 行尾注释永远属于同一行的节点,删除节点时一并删除。
2. 同级、紧贴(中间无空行)的整行注释属于其后第一个数据节点,作为前导注释。
3. 空行会切断归属;被空行隔开的注释和块尾注释都是块级杂项,不属于任何节点。
4. 空行永远不随删除而消失;前导注释是否随节点删除由 `CommentPolicy` 配置。
5. 节点子块内的注释归子块,整体删除节点时随之删除。
6. 三引号多行字符串的内容对改写器不透明,任何操作都不改动其内部字节。

## 自测怎么做的(对应需求第 7 条)

- **固定种子随机生成**:`ncl/gen_test.go` 用可复现种子生成数百份带各种缩进
  (2/4 空格、Tab)、LF/CRLF、引号、整行/行尾注释、空行、多行字符串的配置,
  以及成批、互相不冲突的修改操作。
- **无损往返属性测试**:每份随机文档 `Parse` 后 `Render` 必须与输入字节相等。
- **"笨办法"参照**:`ncl/naive_test.go` 是一个完全独立、只按行切分做文本扫描
  和整行拼接的参照实现;交叉核对两个编辑器对同样的 set/delete 产出完全一致,
  即只改了该改的行、未改动部分一字节不差。
- **重新解析校验**:每次改写后重新 `Parse`,确认结构与预期模型一致。
- **补丁双向字节断言**:每份补丁都验证 `Apply` 得到目标、`Revert` 还原源文件,
  并经过 JSON 序列化往返。
- **注释归属逐例构造**:`ncl/ownership_test.go` 把规范里每种归属情况单独写成
  断言,确认行为与说明逐条一致。

```bash
go test ./...        # 全部测试
go test -race ./...  # 竞态检测
```
