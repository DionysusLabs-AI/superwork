# ADR-010 许可签名 ed25519，无外网校验

- 状态：已接受
- 决策：离线许可证格式 `base64url(payload).base64url(ed25519_sig)`；payload 含 `v/licensee/key_id/features/limits/issued_at/expires_at`；公钥通过 `SUPERWORK_LICENSE_PUBKEY` 注入，私钥仅用于 `cmd/swlic issue` 离线签发。
- 校验：`POST /license/activate` 验签并落库；`GET /license/status` 返回 community / licensed / restricted；`SUPERWORK_REQUIRE_LICENSE=true` 时未激活或许可证过期进入受限模式并返回明确错误码。无电话回拨、无在线校验。
- 工具：`swlic gen-keypair`、`swlic issue`、`swlic verify`。
