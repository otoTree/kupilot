-- +goose Up
ALTER TABLE provisioning_steps
    DROP CONSTRAINT IF EXISTS provisioning_steps_task_id_step_order_host_id_key;

CREATE UNIQUE INDEX IF NOT EXISTS provisioning_steps_task_order_host_unique_idx
    ON provisioning_steps (
        task_id,
        step_order,
        COALESCE(host_id, '00000000-0000-0000-0000-000000000000'::uuid)
    );

-- +goose Down
DROP INDEX IF EXISTS provisioning_steps_task_order_host_unique_idx;

ALTER TABLE provisioning_steps
    ADD CONSTRAINT provisioning_steps_task_id_step_order_host_id_key
    UNIQUE (task_id, step_order, host_id);
