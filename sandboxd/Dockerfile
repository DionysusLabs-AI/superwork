FROM python:3.12-slim-bookworm

ENV PYTHONDONTWRITEBYTECODE=1 \
    PYTHONUNBUFFERED=1 \
    PIP_NO_CACHE_DIR=1

WORKDIR /app
COPY sandboxd/requirements.txt ./requirements.txt
COPY docengine/wheels/ /wheels/
RUN pip install --no-cache-dir --no-index --find-links /wheels -r requirements.txt
COPY sandboxd/app ./app
RUN useradd -m -u 10001 sandbox && mkdir -p /workspace && chown -R sandbox:sandbox /workspace /app
USER 10001
EXPOSE 8000
HEALTHCHECK --interval=15s --timeout=5s --retries=5 CMD python -c "import urllib.request;urllib.request.urlopen('http://127.0.0.1:8000/healthz')" || exit 1
CMD ["uvicorn", "app.main:app", "--host", "0.0.0.0", "--port", "8000", "--workers", "1"]
