# 可选：带 zhparser 中文分词的 PostgreSQL 镜像。
# 构建：docker build -f distro/compose/pg.Dockerfile -t superwork-postgres:16 distro/compose
# 然后在 distro/compose/.env 设置 PG_IMAGE=superwork-postgres:16
# 说明：apt 源不可用或软件包不存在时构建仍然成功，内核会自动启用 bigram 全文回退。
FROM pgvector/pgvector:pg16
RUN apt-get update \
 && (apt-get install -y --no-install-recommends postgresql-16-zhparser || true) \
 && rm -rf /var/lib/apt/lists/*
