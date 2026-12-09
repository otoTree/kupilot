# KubePilot Agent Working Agreement

Before changing this repository:

1. Read `docs/mvp/15-持续开发闭环执行计划.md` completely.
2. Read `docs/mvp/development-state.yaml` and resume from `active_work_package` and its `next_action`.
3. Run `make doctor` and verify the protected `kinelyx-infra` assets before Docker or kind mutations.
4. Deliver vertical slices: migration, service, API/Proto, executor, RBAC, Web, tests and documentation together.
5. Do not advance a work package based on file presence. Run its automated exit gates and record evidence in `development-state.yaml`.

Non-negotiable constraints:

- Never create or start a local Ubuntu VM, Lima, Multipass, UTM, QEMU or equivalent.
- Use only the `kupilot-dev` Compose project and `kupilot-dev` kind cluster locally.
- Never stop, delete or modify `kinelyx-infra` containers, networks, volumes or data.
- Never run global Docker prune commands.
- Use the configured `127.0.0.1:7897` proxy for downloads and bypass it for localhost tests.
- Never edit an applied migration; add a new version.
- OpenAPI is the REST source of truth and Proto is the Agent source of truth.
- Production configuration must reject simulators, dev principals and plaintext Agent Hub transport.
- Keep real Ubuntu/RKE2, AliDNS and Longhorn work marked `implemented_awaiting_external_validation` until evidence exists.

At the end of every development batch:

- run the relevant test gates;
- compare protected Docker assets;
- update `development-state.yaml` evidence, remaining scope and next action;
- update `docs/mvp/12-开发进度与验证状态.md` if the overall classification changed.
