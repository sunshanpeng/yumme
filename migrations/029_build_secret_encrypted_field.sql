-- +goose Up
-- 只转换已有密文的表示，保留原 nonce、认证标签、密钥和构建密钥版本的资源绑定。
ALTER TABLE application_build_secret_versions
    DROP CONSTRAINT application_build_secret_versions_encrypted_value_check,
    ALTER COLUMN encrypted_value TYPE TEXT
        USING 'ENC(v1.master.' || REPLACE(ENCODE(encrypted_value, 'base64'), CHR(10), '') || ')';

ALTER TABLE application_build_secret_versions
    ADD CONSTRAINT application_build_secret_versions_encrypted_value_check CHECK (
        CHAR_LENGTH(encrypted_value) BETWEEN 55 AND 87435
        AND encrypted_value ~ '^ENC[(]v1[.]master[.][A-Za-z0-9+/]+={0,2}[)]$'
    );
