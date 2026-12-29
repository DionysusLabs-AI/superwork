FROM python:3.12-slim-bookworm

ENV PYTHONDONTWRITEBYTECODE=1 \
    PYTHONUNBUFFERED=1 \
    PIP_NO_CACHE_DIR=1

WORKDIR /app
COPY sandboxd/requirements.txt ./requirements.txt
COPY sandboxd/patch_mpl.py /tmp/patch_mpl.py
COPY docengine/wheels/ /wheels/
COPY docengine/wheels_extra/ /wheels_extra/
RUN pip install --no-cache-dir --no-index --find-links /wheels --find-links /wheels_extra -r requirements.txt \
    && python /tmp/patch_mpl.py
# CJK font for charts (WenQuanYi Zen Hei, GPL with font embedding exception)
COPY sandboxd/fonts/ /usr/share/fonts/truetype/sw-fonts/
COPY sandboxd/app ./app
ENV MPLBACKEND=Agg \
    MPLCONFIGDIR=/tmp/mpl
RUN useradd -m -u 10001 sandbox && mkdir -p /workspace /tmp/mpl && chown -R sandbox:sandbox /workspace /app
USER 10001
EXPOSE 8000
HEALTHCHECK --interval=15s --timeout=5s --retries=5 CMD python -c "import urllib.request;urllib.request.urlopen('http://127.0.0.1:8000/healthz')" || exit 1
CMD ["uvicorn", "app.main:app", "--host", "0.0.0.0", "--port", "8000", "--workers", "1"]
