-- +goose Up
UPDATE users SET idp_subject='00000000-0000-0000-0000-000000000001',updated_at=now()
WHERE id='00000000-0000-0000-0000-000000000001' AND idp_subject='dev-user';

-- +goose Down
UPDATE users SET idp_subject='dev-user',updated_at=now()
WHERE id='00000000-0000-0000-0000-000000000001' AND idp_subject='00000000-0000-0000-0000-000000000001';
