-- +goose Up
-- 支持可配置的多模态模型（图片 / 音频 / 视频理解）
ALTER TABLE model_providers DROP CONSTRAINT IF EXISTS model_providers_model_type_check;
ALTER TABLE model_providers ADD CONSTRAINT model_providers_model_type_check CHECK (model_type IN ('chat','embedding','rerank','parse','ocr','multimodal'));

-- +goose Down
ALTER TABLE model_providers DROP CONSTRAINT IF EXISTS model_providers_model_type_check;
ALTER TABLE model_providers ADD CONSTRAINT model_providers_model_type_check CHECK (model_type IN ('chat','embedding','rerank','parse','ocr'));
