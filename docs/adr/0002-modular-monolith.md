# ADR-002 单机优先，模块化单体；仅 docengine / vllm 独立进程

- 状态：已接受
- 决策：`superwork` 单二进制内嵌 Web 控制台（go:embed）与全部内核模块；docengine（Python/FastAPI）负责解析与渲染；vLLM 为可选 profile。demo 容器数 ≤ 6。
- 后果：部署简单、事务边界清晰；解析器用 Python 生态；横向扩展由后续 HA profile 处理，v1 单活 worker 假设已在 jobs 恢复逻辑中注明。
