-- +goose Up
-- 空间角色新增 member（使用者）：可调用已发布应用与工作台，不能编辑/发布/审批
ALTER TABLE space_members DROP CONSTRAINT IF EXISTS space_members_role_check;
ALTER TABLE space_members ADD CONSTRAINT space_members_role_check CHECK (role IN ('admin', 'editor', 'member', 'viewer'));

-- +goose Down
ALTER TABLE space_members DROP CONSTRAINT IF EXISTS space_members_role_check;
ALTER TABLE space_members ADD CONSTRAINT space_members_role_check CHECK (role IN ('admin', 'editor', 'viewer'));
