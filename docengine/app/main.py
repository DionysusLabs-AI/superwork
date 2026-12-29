"""SuperWork docengine — document parsing & rendering sidecar (Apache-2.0).

Internal service. Listens on :8000; only reachable on the internal compose network.
Endpoints:
  GET  /healthz
  POST /parse   (multipart file) -> IR: {markdown, pages[{page,text,blocks[{text,bbox}]}], tables, meta}
  POST /render  (JSON) -> docx / pptx / xlsx / gongwen bytes
  POST /ocr     (multipart image) -> optional (PaddleOCR when installed)
"""
from __future__ import annotations

import io
import json
import os
import re
import threading
import time
from typing import Any, Dict, List, Optional
from urllib.parse import quote

from fastapi import FastAPI, File, Form, HTTPException, UploadFile
from fastapi.responses import JSONResponse, StreamingResponse
from pydantic import BaseModel

APP_VERSION = "1.0.0"
MAX_UPLOAD = int(os.environ.get("DOCENGINE_MAX_MB", "80")) * 1024 * 1024

app = FastAPI(title="SuperWork docengine", version=APP_VERSION)


_OCR_LOCK = threading.Lock()
_OCR_ENGINE: Any = None
_OCR_INIT_ERROR: Optional[str] = None


def _ocr_available() -> bool:
    try:
        import paddleocr  # noqa: F401
        return True
    except Exception:
        return False


def _get_ocr_engine() -> Any:
    """Lazy PaddleOCR singleton (supports PaddleOCR 2.x and 3.x constructors)."""
    global _OCR_ENGINE, _OCR_INIT_ERROR
    if _OCR_ENGINE is not None:
        return _OCR_ENGINE
    with _OCR_LOCK:
        if _OCR_ENGINE is not None:
            return _OCR_ENGINE
        from paddleocr import PaddleOCR  # type: ignore

        lang = os.environ.get("OCR_LANG", "ch")
        # 关闭 oneDNN/MKLDNN，规避 PaddlePaddle 3.x CPU PIR 指令不兼容问题
        os.environ.setdefault("FLAGS_use_mkldnn", "0")
        try:
            _OCR_ENGINE = PaddleOCR(
                lang=lang,
                use_doc_orientation_classify=False,
                use_doc_unwarping=False,
                use_textline_orientation=True,
                enable_mkldnn=False,
            )
        except TypeError:
            try:
                _OCR_ENGINE = PaddleOCR(
                    lang=lang,
                    use_doc_orientation_classify=False,
                    use_doc_unwarping=False,
                    use_textline_orientation=True,
                )
            except TypeError:
                _OCR_ENGINE = PaddleOCR(use_angle_cls=True, lang=lang, show_log=False)
        return _OCR_ENGINE


def _poly_bbox(box: Any) -> List[float]:
    try:
        pts = box.tolist() if hasattr(box, "tolist") else box
        xs = [float(p[0]) for p in pts]
        ys = [float(p[1]) for p in pts]
        return [min(xs), min(ys), max(xs), max(ys)]
    except Exception:
        return [0.0, 0.0, 0.0, 0.0]


def _ocr_image_bytes(data: bytes) -> List[Dict[str, Any]]:
    import numpy as np
    from PIL import Image

    img = np.array(Image.open(io.BytesIO(data)).convert("RGB"))
    engine = _get_ocr_engine()
    lines: List[Dict[str, Any]] = []
    # PaddleOCR 3.x: predict() returns result objects/dicts with rec_texts/rec_scores/rec_polys
    if hasattr(engine, "predict"):
        try:
            results = engine.predict(img)
            for res in results or []:
                payload: Any = None
                if isinstance(res, dict):
                    payload = res.get("res", res)
                else:
                    j = getattr(res, "json", None)
                    if j is not None:
                        payload = j() if callable(j) else j
                        if isinstance(payload, dict) and "res" in payload:
                            payload = payload["res"]
                if not isinstance(payload, dict):
                    continue
                texts = payload.get("rec_texts") or []
                scores = payload.get("rec_scores") or []
                polys = payload.get("rec_polys") or payload.get("dt_polys") or []
                for i, txt in enumerate(texts):
                    conf = float(scores[i]) if i < len(scores) else 0.0
                    bbox = _poly_bbox(polys[i]) if i < len(polys) else [0.0, 0.0, 0.0, 0.0]
                    lines.append({"text": str(txt), "bbox": bbox, "confidence": conf})
            if lines:
                return lines
        except Exception:
            lines = []
    # PaddleOCR 2.x: ocr(img, cls=True) -> [[ [box, (text, score)], ... ]]
    if hasattr(engine, "ocr"):
        try:
            result = engine.ocr(img, cls=True)
            for page in result or []:
                for item in page or []:
                    try:
                        box, rec = item
                        txt, conf = rec
                        lines.append({"text": str(txt), "bbox": _poly_bbox(box), "confidence": float(conf)})
                    except Exception:
                        continue
        except TypeError:
            result = engine.ocr(img)
            for page in result or []:
                for item in page or []:
                    try:
                        box, rec = item
                        txt, conf = rec
                        lines.append({"text": str(txt), "bbox": _poly_bbox(box), "confidence": float(conf)})
                    except Exception:
                        continue
    return lines


def _pdf_page_ocr(data: bytes, page_index: int) -> List[Dict[str, Any]]:
    if not _ocr_available():
        return []
    try:
        import pypdfium2 as pdfium  # type: ignore

        pdf = pdfium.PdfDocument(data)
        page = pdf[page_index]
        bitmap = page.render(scale=2.0)
        pil = bitmap.to_pil()
        buf = io.BytesIO()
        pil.save(buf, format="PNG")
        pdf.close()
        return _ocr_image_bytes(buf.getvalue())
    except Exception:
        return []


def _capabilities() -> Dict[str, Any]:
    caps = {"pypdf": False, "docx": False, "pptx": False, "xlsx": False, "ocr": False, "docling": False, "ocr_engine": "", "pymupdf": False, "pdf_render": False}
    try:
        import pypdf  # noqa: F401
        caps["pypdf"] = True
    except Exception:
        pass
    try:
        import docx  # noqa: F401
        caps["docx"] = True
    except Exception:
        pass
    try:
        import pptx  # noqa: F401
        caps["pptx"] = True
    except Exception:
        pass
    try:
        import openpyxl  # noqa: F401
        caps["xlsx"] = True
    except Exception:
        pass
    if _ocr_available():
        caps["ocr"] = True
        caps["ocr_engine"] = "paddleocr"
    try:
        import fitz  # noqa: F401
        caps["pymupdf"] = True
    except Exception:
        pass
    try:
        import pypdfium2  # noqa: F401
        caps["pdf_render"] = True
    except Exception:
        caps["pdf_render"] = False
    try:
        import docling  # noqa: F401
        caps["docling"] = True
    except Exception:
        pass
    return caps


@app.get("/healthz")
def healthz() -> Dict[str, Any]:
    return {"status": "ok", "version": APP_VERSION, "capabilities": _capabilities(), "ts": time.time()}


def _page(page: int, text: str, blocks: Optional[List[Dict[str, Any]]] = None) -> Dict[str, Any]:
    if blocks is None:
        blocks = [{"text": text, "bbox": [0, 0, 612, 792]}] if text.strip() else []
    return {"page": page, "text": text, "blocks": blocks}


def _parse_pdf_pymupdf(data: bytes) -> Dict[str, Any]:
    import pymupdf  # type: ignore

    doc = pymupdf.open(stream=data, filetype="pdf")
    pages: List[Dict[str, Any]] = []
    md_parts: List[str] = []
    ocr_pages = 0
    for idx in range(len(doc)):
        page = doc[idx]
        w = float(page.rect.width or 595)
        h = float(page.rect.height or 842)
        blocks: List[Dict[str, Any]] = []
        try:
            for b in page.get_text("blocks"):
                if len(b) >= 7 and int(b[6]) == 0:
                    t = str(b[4] or "").strip()
                    if t:
                        blocks.append({"text": t, "bbox": [float(b[0]), float(b[1]), float(b[2]), float(b[3])]})
        except Exception:
            blocks = []
        pg_text = "\n".join(b["text"] for b in blocks)
        if not pg_text.strip() and _ocr_available():
            olines = _pdf_page_ocr(data, idx)
            if olines:
                blocks = [{"text": l["text"], "bbox": l["bbox"]} for l in olines]
                pg_text = "\n".join(l["text"] for l in olines)
                ocr_pages += 1
        pg = _page(idx + 1, pg_text, blocks)
        pg["width"] = w
        pg["height"] = h
        pages.append(pg)
        if pg_text.strip():
            md_parts.append(f"<!-- page {idx + 1} -->\n{pg_text}")
    doc.close()
    return {
        "markdown": "\n\n".join(md_parts),
        "pages": pages,
        "tables": [],
        "meta": {"parser": "pymupdf+paddleocr" if ocr_pages else "pymupdf", "page_count": len(pages), "ocr_pages": ocr_pages},
    }


def parse_pdf(data: bytes) -> Dict[str, Any]:
    """PDF 解析：优先 PyMuPDF 获取精确段落 bbox（用于原文定位高亮），不可用时回退 pypdf。"""
    try:
        import pymupdf  # noqa: F401
        return _parse_pdf_pymupdf(data)
    except Exception:
        pass
    from pypdf import PdfReader

    reader = PdfReader(io.BytesIO(data))
    pages: List[Dict[str, Any]] = []
    md_parts: List[str] = []
    ocr_pages = 0
    for idx, page in enumerate(reader.pages):
        try:
            text = page.extract_text() or ""
        except Exception:
            text = ""
        try:
            w = float(page.mediabox.width or 595)
            h = float(page.mediabox.height or 842)
        except Exception:
            w, h = 595.0, 842.0
        blocks: List[Dict[str, Any]] = []
        for ln in text.splitlines():
            t = ln.strip()
            if t:
                blocks.append({"text": t, "bbox": [36, 36, 559, 806]})
        pg_text = "\n".join(b["text"] for b in blocks) if blocks else text
        ocr_used = False
        if not pg_text.strip() and _ocr_available():
            olines = _pdf_page_ocr(data, idx)
            if olines:
                blocks = [{"text": l["text"], "bbox": l["bbox"]} for l in olines]
                pg_text = "\n".join(l["text"] for l in olines)
                ocr_used = True
                ocr_pages += 1
        pg = _page(idx + 1, pg_text, blocks)
        pg["width"] = w
        pg["height"] = h
        pages.append(pg)
        if pg_text.strip():
            md_parts.append(f"<!-- page {idx + 1} -->\n{pg_text}")
    return {
        "markdown": "\n\n".join(md_parts),
        "pages": pages,
        "tables": [],
        "meta": {"parser": "pypdf+paddleocr" if ocr_pages else "pypdf", "page_count": len(pages), "ocr_pages": ocr_pages},
    }


def parse_docx(data: bytes) -> Dict[str, Any]:
    import docx

    d = docx.Document(io.BytesIO(data))
    paragraphs = [p.text.strip() for p in d.paragraphs if p.text and p.text.strip()]
    tables: List[Dict[str, Any]] = []
    md_lines: List[str] = []
    for p in d.paragraphs:
        t = p.text.strip()
        if not t:
            continue
        style = (p.style.name or "").lower() if p.style else ""
        if style.startswith("heading"):
            lvl = "".join(c for c in style if c.isdigit()) or "1"
            md_lines.append("#" * min(int(lvl), 6) + " " + t)
        else:
            md_lines.append(t)
    for ti, tbl in enumerate(d.tables):
        rows = []
        for row in tbl.rows:
            rows.append([c.text.strip().replace("\n", " ") for c in row.cells])
        if not rows:
            continue
        header = rows[0]
        md = "| " + " | ".join(header) + " |\n| " + " | ".join(["---"] * len(header)) + " |\n"
        for r in rows[1:]:
            md += "| " + " | ".join(r) + " |\n"
        tables.append({"page": 1, "markdown": md})
        md_lines.append("\n" + md)
    full = "\n".join(md_lines)
    # approximate pagination by character budget
    page_chars = 2800
    pages: List[Dict[str, Any]] = []
    chunks = [full[i:i + page_chars] for i in range(0, max(len(full), 1), page_chars)]
    for i, ch in enumerate(chunks):
        pages.append(_page(i + 1, ch, [{"text": ch, "bbox": [0, 0, 595, 842]}] if ch.strip() else []))
    return {"markdown": full, "pages": pages, "tables": tables, "meta": {"parser": "python-docx", "page_count": len(pages)}}


def parse_xlsx(data: bytes) -> Dict[str, Any]:
    import openpyxl

    wb = openpyxl.load_workbook(io.BytesIO(data), read_only=True, data_only=True)
    pages: List[Dict[str, Any]] = []
    tables: List[Dict[str, Any]] = []
    md_parts: List[str] = []
    for si, ws in enumerate(wb.worksheets):
        rows: List[List[str]] = []
        for row in ws.iter_rows(values_only=True):
            cells = ["" if v is None else str(v).strip() for v in row]
            if any(cells):
                rows.append(cells)
        if not rows:
            continue
        width = max(len(r) for r in rows)
        rows = [r + [""] * (width - len(r)) for r in rows]
        md = "| " + " | ".join(rows[0]) + " |\n| " + " | ".join(["---"] * width) + " |\n"
        for r in rows[1:]:
            md += "| " + " | ".join(r) + " |\n"
        tables.append({"page": si + 1, "markdown": md, "sheet": ws.title})
        pages.append(_page(si + 1, md, [{"text": md, "bbox": [0, 0, 842, 595]}]))
        md_parts.append(f"## {ws.title}\n\n{md}")
    wb.close()
    return {"markdown": "\n\n".join(md_parts), "pages": pages, "tables": tables, "meta": {"parser": "openpyxl", "page_count": len(pages)}}


def parse_pptx(data: bytes) -> Dict[str, Any]:
    from pptx import Presentation

    prs = Presentation(io.BytesIO(data))
    pages: List[Dict[str, Any]] = []
    md_parts: List[str] = []
    for i, slide in enumerate(prs.slides):
        texts: List[str] = []
        for shape in slide.shapes:
            if getattr(shape, "has_text_frame", False) and shape.text_frame is not None:
                t = shape.text_frame.text.strip()
                if t:
                    texts.append(t)
            if getattr(shape, "has_table", False):
                tbl = shape.table
                rows = ["| " + " | ".join(c.text.strip() for c in r.cells) + " |" for r in tbl.rows]
                texts.append("\n".join(rows))
        pg_text = "\n".join(texts)
        pages.append(_page(i + 1, pg_text, [{"text": pg_text, "bbox": [0, 0, 960, 540]}] if pg_text else []))
        if pg_text.strip():
            md_parts.append(f"## Slide {i + 1}\n\n{pg_text}")
    return {"markdown": "\n\n".join(md_parts), "pages": pages, "tables": [], "meta": {"parser": "python-pptx", "page_count": len(pages)}}


def parse_html(data: bytes) -> Dict[str, Any]:
    from bs4 import BeautifulSoup

    soup = BeautifulSoup(data.decode("utf-8", errors="ignore"), "lxml")
    for tag in soup(["script", "style", "noscript"]):
        tag.decompose()
    text = soup.get_text("\n")
    lines = [ln.strip() for ln in text.splitlines() if ln.strip()]
    full = "\n".join(lines)
    return parse_text(full, "html")


def parse_text(text: str, parser: str) -> Dict[str, Any]:
    pages: List[Dict[str, Any]] = []
    page_chars = 2800
    chunks = [text[i:i + page_chars] for i in range(0, max(len(text), 1), page_chars)] or [""]
    for i, ch in enumerate(chunks):
        pages.append(_page(i + 1, ch, [{"text": ch, "bbox": [0, 0, 595, 842]}] if ch.strip() else []))
    return {"markdown": text, "pages": pages, "tables": [], "meta": {"parser": parser, "page_count": len(pages)}}


def parse_image(data: bytes) -> Dict[str, Any]:
    """OCR an image (png/jpg/webp/bmp/tiff) with PaddleOCR into a one-page IR."""
    if not _ocr_available():
        raise RuntimeError("PaddleOCR 未安装，无法解析图片")
    from PIL import Image

    im = Image.open(io.BytesIO(data))
    w, h = float(im.width), float(im.height)
    lines = _ocr_image_bytes(data)
    text = "\n".join(l["text"] for l in lines)
    blocks = [{"text": l["text"], "bbox": l["bbox"]} for l in lines]
    pg = _page(1, text, blocks)
    pg["width"], pg["height"] = w, h
    return {
        "markdown": text,
        "pages": [pg],
        "tables": [],
        "meta": {"parser": "paddleocr", "line_count": len(lines)},
    }


@app.post("/parse")
def parse(file: UploadFile = File(...)) -> JSONResponse:
    data = file.file.read()
    if len(data) > MAX_UPLOAD:
        raise HTTPException(status_code=413, detail="file too large")
    name = (file.filename or "upload").lower()
    ext = name.rsplit(".", 1)[-1] if "." in name else ""
    t0 = time.time()
    try:
        if ext == "pdf" or file.content_type == "application/pdf":
            ir = parse_pdf(data)
        elif ext == "docx":
            ir = parse_docx(data)
        elif ext in ("xlsx", "xlsm"):
            ir = parse_xlsx(data)
        elif ext == "pptx":
            ir = parse_pptx(data)
        elif ext in ("html", "htm"):
            ir = parse_html(data)
        elif ext in ("md", "markdown", "txt", "csv", "json", "log"):
            ir = parse_text(data.decode("utf-8", errors="ignore"), "text")
        elif ext in ("png", "jpg", "jpeg", "webp", "bmp", "tif", "tiff", "gif"):
            ir = parse_image(data)
        else:
            # try PDF magic, then plain text fallback
            if data[:4] == b"%PDF":
                ir = parse_pdf(data)
            else:
                ir = parse_text(data.decode("utf-8", errors="ignore"), "text")
    except Exception as exc:  # noqa: BLE001
        return JSONResponse(status_code=422, content={"error": {"code": "E_PARSE_FAILED", "message": str(exc)}})
    ir["meta"]["filename"] = file.filename
    ir["meta"]["mime"] = file.content_type or ""
    ir["meta"]["size"] = len(data)
    ir["meta"]["parse_ms"] = int((time.time() - t0) * 1000)
    return JSONResponse(content=ir)


class RenderSection(BaseModel):
    heading: Optional[str] = None
    body: Optional[str] = None
    bullets: Optional[List[str]] = None


class RenderTable(BaseModel):
    headers: List[str] = []
    rows: List[List[str]] = []


class RenderRequest(BaseModel):
    format: str = "docx"
    title: str = "报告"
    subtitle: Optional[str] = None
    author: Optional[str] = None
    date: Optional[str] = None
    content: Optional[str] = None
    sections: List[RenderSection] = []
    tables: List[RenderTable] = []
    filename: Optional[str] = None


def _docx_bytes(req: RenderRequest, gongwen: bool = False) -> bytes:
    import docx
    from docx.shared import Pt, Cm
    from docx.enum.text import WD_ALIGN_PARAGRAPH

    d = docx.Document()
    if gongwen:
        sec = d.sections[0]
        sec.page_width = Cm(21.0)
        sec.page_height = Cm(29.7)
        sec.top_margin = Cm(3.7)
        sec.bottom_margin = Cm(3.5)
        sec.left_margin = Cm(2.8)
        sec.right_margin = Cm(2.6)
    style = d.styles["Normal"]
    style.font.name = "仿宋_GB2312" if gongwen else "Calibri"
    style.font.size = Pt(16 if gongwen else 11)

    title = d.add_paragraph()
    title.alignment = WD_ALIGN_PARAGRAPH.CENTER
    tr = title.add_run(req.title)
    tr.bold = True
    tr.font.size = Pt(22 if gongwen else 20)
    if req.subtitle:
        p = d.add_paragraph()
        p.alignment = WD_ALIGN_PARAGRAPH.CENTER
        p.add_run(req.subtitle)
    if req.date or req.author:
        p = d.add_paragraph()
        p.alignment = WD_ALIGN_PARAGRAPH.CENTER
        p.add_run(" ".join(x for x in [req.author, req.date] if x))
    if req.content:
        for para in req.content.split("\n\n"):
            if para.strip():
                d.add_paragraph(para.strip())
    for s in req.sections:
        if s.heading:
            h = d.add_heading(s.heading, level=1)
            if gongwen:
                h.alignment = WD_ALIGN_PARAGRAPH.LEFT
        if s.body:
            for para in s.body.split("\n\n"):
                if para.strip():
                    d.add_paragraph(para.strip())
        for b in s.bullets or []:
            d.add_paragraph(b, style="List Bullet")
    for t in req.tables:
        if not t.headers:
            continue
        tbl = d.add_table(rows=1, cols=len(t.headers))
        tbl.style = "Table Grid"
        for i, htxt in enumerate(t.headers):
            tbl.rows[0].cells[i].text = str(htxt)
        for r in t.rows:
            cells = tbl.add_row().cells
            for i in range(min(len(r), len(t.headers))):
                cells[i].text = str(r[i])
    buf = io.BytesIO()
    d.save(buf)
    return buf.getvalue()


def _pptx_bytes(req: RenderRequest) -> bytes:
    from pptx import Presentation
    from pptx.util import Inches, Pt

    prs = Presentation()
    layout = prs.slide_layouts[1]
    slides_data: List[Dict[str, Any]] = []
    if req.sections:
        for s in req.sections:
            bullets = list(s.bullets or [])
            if s.body:
                bullets = [x.strip() for x in s.body.split("\n") if x.strip()] + bullets
            slides_data.append({"title": s.heading or req.title, "bullets": bullets[:8]})
    else:
        slides_data.append({"title": req.title, "bullets": [req.content or ""]})
    for sd in slides_data:
        slide = prs.slides.add_slide(layout)
        slide.shapes.title.text = sd["title"]
        tf = slide.placeholders[1].text_frame
        tf.clear()
        for i, b in enumerate(sd["bullets"]):
            p = tf.paragraphs[0] if i == 0 else tf.add_paragraph()
            p.text = str(b)
            p.font.size = Pt(18)
    buf = io.BytesIO()
    prs.save(buf)
    return buf.getvalue()


def _xlsx_bytes(req: RenderRequest) -> bytes:
    import openpyxl

    wb = openpyxl.Workbook()
    ws = wb.active
    ws.title = "报告"
    ws.append([req.title])
    ws["A1"].font = openpyxl.styles.Font(bold=True, size=14)
    row = 3
    for t in req.tables:
        if t.headers:
            ws.append(t.headers)
            row += 1
        for r in t.rows:
            ws.append(r)
            row += 1
        row += 1
    if not req.tables and req.content:
        for line in req.content.splitlines():
            ws.append([line])
    buf = io.BytesIO()
    wb.save(buf)
    return buf.getvalue()


@app.post("/render")
def render(req: RenderRequest) -> StreamingResponse:
    fmt = req.format.lower()
    if fmt in ("docx",):
        data = _docx_bytes(req, False)
        media = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
        ext = "docx"
    elif fmt in ("gongwen", "gongwen-docx"):
        data = _docx_bytes(req, True)
        media = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
        ext = "docx"
    elif fmt == "pptx":
        data = _pptx_bytes(req)
        media = "application/vnd.openxmlformats-officedocument.presentationml.presentation"
        ext = "pptx"
    elif fmt == "xlsx":
        data = _xlsx_bytes(req)
        media = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
        ext = "xlsx"
    else:
        raise HTTPException(status_code=400, detail="unsupported format")
    filename = req.filename or f"{req.title}.{ext}"
    if not filename.endswith("." + ext):
        filename += "." + ext
    return StreamingResponse(io.BytesIO(data), media_type=media, headers={"Content-Disposition": f"attachment; filename*=UTF-8''{quote(filename)}"})


@app.post("/ocr")
def ocr(file: UploadFile = File(...)) -> JSONResponse:
    if not _ocr_available():
        return JSONResponse(status_code=501, content={"error": {"code": "E_MODEL_UNAVAILABLE", "message": "OCR 未安装（PaddleOCR）"}})
    data = file.file.read()
    if not data:
        return JSONResponse(status_code=400, content={"error": {"code": "E_VALIDATION", "message": "empty image"}})
    try:
        lines = _ocr_image_bytes(data)
    except Exception as exc:  # noqa: BLE001
        return JSONResponse(status_code=422, content={"error": {"code": "E_OCR_FAILED", "message": str(exc)}})
    return JSONResponse(content={"engine": "paddleocr", "lines": lines, "text": "\n".join(x["text"] for x in lines)})


@app.post("/render_page")
def render_page(file: UploadFile = File(...), page: int = Form(1), scale: float = Form(1.6)) -> StreamingResponse:
    """Render one PDF page to PNG (used by the scenario document viewer for source highlighting).
    Prefer PyMuPDF (renders non-embedded CJK fonts), fallback to pypdfium2."""
    data = file.file.read()
    try:
        import pymupdf  # type: ignore

        doc = pymupdf.open(stream=data, filetype="pdf")
        idx = max(0, min(page - 1, len(doc) - 1))
        pix = doc[idx].get_pixmap(matrix=pymupdf.Matrix(scale, scale))
        png = pix.tobytes("png")
        doc.close()
        return StreamingResponse(io.BytesIO(png), media_type="image/png")
    except Exception:
        pass
    try:
        import pypdfium2 as pdfium  # type: ignore

        pdf = pdfium.PdfDocument(data)
        idx = max(0, min(page - 1, len(pdf) - 1))
        bitmap = pdf[idx].render(scale=scale)
        pil = bitmap.to_pil()
        pdf.close()
        buf = io.BytesIO()
        pil.save(buf, format="PNG")
        return StreamingResponse(io.BytesIO(buf.getvalue()), media_type="image/png")
    except Exception as exc:  # noqa: BLE001
        raise HTTPException(status_code=422, detail=f"render_page failed: {exc}")
