FROM python:3.12-slim-bookworm

ENV PYTHONDONTWRITEBYTECODE=1 \
    PYTHONUNBUFFERED=1 \
    PIP_NO_CACHE_DIR=1 \
    PIP_DEFAULT_TIMEOUT=120

WORKDIR /app

# 优先使用预下载的离线 wheels（docengine/wheels/*.whl，cp312 manylinux）；没有时回退在线安装。
# 在线安装可用 --build-arg PIP_INDEX_URL=https://pypi.org/simple 切换官方源
ARG PIP_INDEX_URL=https://pypi.tuna.tsinghua.edu.cn/simple
COPY requirements.txt ./
COPY wheels/ /wheels/
RUN if ls /wheels/*.whl >/dev/null 2>&1; then \
      pip install --no-cache-dir --no-index --find-links /wheels -r requirements.txt; \
    else \
      pip install --no-cache-dir --retries 10 --timeout 60 -i "${PIP_INDEX_URL}" --extra-index-url https://pypi.org/simple -r requirements.txt; \
    fi

# 可选：PaddleOCR（图片/扫描件 OCR）。默认关闭以控制镜像体积；客户需要时构建参数 INSTALL_OCR=true
ARG INSTALL_OCR=false
COPY requirements-ocr.txt ./
RUN if [ "$INSTALL_OCR" = "true" ]; then \
      apt-get update && apt-get install -y --no-install-recommends libgomp1 libgl1 && rm -rf /var/lib/apt/lists/*; \
      if ls /wheels-ocr/*.whl >/dev/null 2>&1; then \
        pip install --no-cache-dir --no-index --find-links /wheels-ocr -r requirements-ocr.txt; \
      else \
        pip install --no-cache-dir --retries 10 --timeout 120 -i "${PIP_INDEX_URL}" --extra-index-url https://pypi.org/simple -r requirements-ocr.txt; \
      fi; \
    fi

COPY app ./app

# Optional heavy parsers are NOT installed by default (image size / licence hygiene):
#   INSTALL_OCR=true  -> PaddleOCR + PaddlePaddle + PyMuPDF (image & scanned PDF OCR)
#   pip install docling  # MIT, extra parser (optional)

RUN useradd -m -u 10001 docengine
USER docengine

EXPOSE 8000
HEALTHCHECK --interval=15s --timeout=5s --retries=5 CMD python -c "import urllib.request;urllib.request.urlopen('http://127.0.0.1:8000/healthz')" || exit 1

# OCR 场景下多 worker 会重复加载 PaddleOCR 模型并可能引发子进程崩溃，默认单 worker + 线程池处理请求
CMD ["uvicorn", "app.main:app", "--host", "0.0.0.0", "--port", "8000", "--workers", "1"]
