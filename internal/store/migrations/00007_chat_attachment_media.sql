-- +goose Up
-- 工作台/门户附件支持图片、音频、视频：原文件存对象存储，OCR 文本与多模态分析结果落库
ALTER TABLE chat_attachments ADD COLUMN IF NOT EXISTS media_kind text NOT NULL DEFAULT '';
ALTER TABLE chat_attachments ADD COLUMN IF NOT EXISTS s3_key text NOT NULL DEFAULT '';
ALTER TABLE chat_attachments ADD COLUMN IF NOT EXISTS analysis text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE chat_attachments DROP COLUMN IF EXISTS analysis;
ALTER TABLE chat_attachments DROP COLUMN IF EXISTS s3_key;
ALTER TABLE chat_attachments DROP COLUMN IF EXISTS media_kind;
