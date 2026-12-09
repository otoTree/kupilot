import React from "react";
import {
  api,
  setActiveTenant,
  type AgentConnection,
  type AgentCommand,
  type ClusterResourceSummary,
  type AgentRegistrationToken,
  type Approval,
  type Application,
  type ApplicationVolume,
  type Artifact,
  type AuditEvent,
  type Cluster,
  type Environment,
  type Exposure,
  type ExposureStatus,
  type Me,
  type Member,
  type Project,
  type PlacementTarget,
  type QuotaPolicy,
  type Release,
  type ReleaseLogView,
  type ReleaseObservation,
  type ReleaseReport,
  type TestVerification,
  type Role,
  type StorageProfile,
} from "./api";
import { environmentLabel, toSlug } from "./utils";

const roleNames: Record<string, string> = {
  enterprise_admin: "企业管理员",
  ops_engineer: "运维工程师",
  developer_viewer: "开发只读",
  auditor: "审计员",
};

export function App() {
  const [me, setMe] = React.useState<Me | null>(null);
  const [projects, setProjects] = React.useState<Project[]>([]);
  const [selectedID, setSelectedID] = React.useState("");
  const [environments, setEnvironments] = React.useState<Environment[]>([]);
  const [applications, setApplications] = React.useState<Application[]>([]);
  const [auditEvents, setAuditEvents] = React.useState<AuditEvent[]>([]);
  const [members, setMembers] = React.useState<Member[]>([]);
  const [roles, setRoles] = React.useState<Role[]>([]);
  const [artifacts, setArtifacts] = React.useState<Artifact[]>([]);
  const [releases, setReleases] = React.useState<Release[]>([]);
  const [releaseObservation, setReleaseObservation] =
    React.useState<ReleaseObservation | null>(null);
  const [releaseLog, setReleaseLog] = React.useState<ReleaseLogView | null>(
    null,
  );
  const [releaseReport, setReleaseReport] =
    React.useState<ReleaseReport | null>(null);
  const [requestingLogs, setRequestingLogs] = React.useState(false);
  const [testVerifications, setTestVerifications] = React.useState<
    TestVerification[]
  >([]);
  const [approvals, setApprovals] = React.useState<Approval[]>([]);
  const [placementTargets, setPlacementTargets] = React.useState<
    PlacementTarget[]
  >([]);
  const [quota, setQuota] = React.useState<QuotaPolicy | null>(null);
  const [exposures, setExposures] = React.useState<Exposure[]>([]);
  const [exposureStatuses, setExposureStatuses] = React.useState<
    Record<string, ExposureStatus>
  >({});
  const [volumes, setVolumes] = React.useState<ApplicationVolume[]>([]);
  const [storageProfiles, setStorageProfiles] = React.useState<
    StorageProfile[]
  >([]);
  const [clusters, setClusters] = React.useState<Cluster[]>([]);
  const [registrationTokens, setRegistrationTokens] = React.useState<
    AgentRegistrationToken[]
  >([]);
  const [agentConnections, setAgentConnections] = React.useState<
    AgentConnection[]
  >([]);
  const [agentCommands, setAgentCommands] = React.useState<AgentCommand[]>([]);
  const [clusterResources, setClusterResources] = React.useState<
    ClusterResourceSummary[]
  >([]);
  const [loading, setLoading] = React.useState(true);
  const [error, setError] = React.useState("");
  const [showCreate, setShowCreate] = React.useState(false);
  const [creating, setCreating] = React.useState(false);
  const [projectName, setProjectName] = React.useState("");
  const [projectSlug, setProjectSlug] = React.useState("");

  const loadFoundation = React.useCallback(async () => {
    setLoading(true);
    setError("");
    try {
      const identity = await api.me();
      const [projectItems, audits] = await Promise.all([
        api.projects(),
        identity.roles.some((role) =>
          ["enterprise_admin", "audit_viewer"].includes(role),
        )
          ? api.auditEvents()
          : Promise.resolve([]),
      ]);
      setMe(identity);
      setProjects(projectItems);
      setAuditEvents(audits);
      setSelectedID((current) => current || projectItems[0]?.id || "");
      if (identity.roles.includes("enterprise_admin")) {
        const [memberItems, roleItems] = await Promise.all([
          api.members(),
          api.roles(),
        ]);
        setMembers(memberItems);
        setRoles(roleItems);
      }
      if (
        identity.roles.includes("enterprise_admin") ||
        identity.roles.includes("production_approver")
      ) {
        setApprovals(await api.approvals());
      } else {
        setApprovals([]);
      }
      if (identity.roles.includes("platform_admin")) {
        const clusterItems = await api.clusters();
        setClusters(clusterItems);
        if (clusterItems[0]) {
          const [tokenItems, agentItems, commandItems, resourceItems] =
            await Promise.all([
              api.registrationTokens(clusterItems[0].id),
              api.agentConnections(clusterItems[0].id),
              api.agentCommands(clusterItems[0].id),
              api.clusterResources(clusterItems[0].id),
            ]);
          setRegistrationTokens(tokenItems);
          setAgentConnections(agentItems);
          setAgentCommands(commandItems);
          setClusterResources(resourceItems);
        }
      }
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : String(reason));
    } finally {
      setLoading(false);
    }
  }, []);

  React.useEffect(() => void loadFoundation(), [loadFoundation]);

  React.useEffect(() => {
    if (!selectedID) {
      setEnvironments([]);
      setApplications([]);
      return;
    }
    let active = true;
    Promise.all([api.environments(selectedID), api.applications(selectedID)])
      .then(([environmentItems, applicationItems]) => {
        if (active) {
          setEnvironments(environmentItems);
          setApplications(applicationItems);
        }
      })
      .catch(
        (reason) =>
          active &&
          setError(reason instanceof Error ? reason.message : String(reason)),
      );
    return () => {
      active = false;
    };
  }, [selectedID]);

  const selectedEnvironment = environments[0];
  React.useEffect(() => {
    if (!selectedEnvironment) {
      setPlacementTargets([]);
      setQuota(null);
      setStorageProfiles([]);
      return;
    }
    const request = {
      cpu_millis: 250,
      memory_bytes: 256 * 1024 * 1024,
      replicas: 1,
    };
    void api
      .placementTargets(selectedEnvironment.id, request)
      .then(setPlacementTargets)
      .catch((reason) =>
        setError(reason instanceof Error ? reason.message : String(reason)),
      );
    void api
      .quota(selectedEnvironment.id)
      .then(setQuota)
      .catch(() => setQuota(null));
    void api
      .storageProfiles(selectedEnvironment.id)
      .then(setStorageProfiles)
      .catch(() => setStorageProfiles([]));
  }, [selectedEnvironment?.id]);

  const selectedApplication = applications[0];
  React.useEffect(() => {
    if (!selectedApplication) {
      setArtifacts([]);
      setReleases([]);
      setReleaseObservation(null);
      setReleaseLog(null);
      setReleaseReport(null);
      setTestVerifications([]);
      setExposures([]);
      setExposureStatuses({});
      setVolumes([]);
      return;
    }
    const canReadDeliveryDetails = Boolean(
      me?.roles.some((role) =>
        ["enterprise_admin", "ops_release"].includes(role),
      ),
    );
    Promise.all([
      canReadDeliveryDetails
        ? api.artifacts(selectedApplication.id)
        : Promise.resolve([]),
      api.releases(selectedApplication.id),
      canReadDeliveryDetails
        ? api.exposures(selectedApplication.id)
        : Promise.resolve([]),
      canReadDeliveryDetails
        ? api.volumes(selectedApplication.id)
        : Promise.resolve([]),
    ])
      .then(([artifactItems, releaseItems, exposureItems, volumeItems]) => {
        setArtifacts(artifactItems);
        setReleases(releaseItems);
        setReleaseLog(null);
        setReleaseReport(null);
        if (releaseItems[0]) {
          void api
            .releaseObservation(releaseItems[0].id)
            .then(setReleaseObservation)
            .catch(() => setReleaseObservation(null));
          void api
            .testVerifications(releaseItems[0].id)
            .then(setTestVerifications)
            .catch(() => setTestVerifications([]));
          if (releaseItems[0].status === "succeeded") {
            void api
              .releaseReport(releaseItems[0].id)
              .then(setReleaseReport)
              .catch(() => setReleaseReport(null));
          }
        } else {
          setReleaseObservation(null);
          setTestVerifications([]);
        }
        setExposures(exposureItems);
        if (canReadDeliveryDetails && exposureItems.length) {
          void Promise.all(
            exposureItems.map((item) => api.exposureStatus(item.id)),
          ).then((items) =>
            setExposureStatuses(
              Object.fromEntries(items.map((item) => [item.exposure.id, item])),
            ),
          );
        } else {
          setExposureStatuses({});
        }
        setVolumes(volumeItems);
      })
      .catch((reason) =>
        setError(reason instanceof Error ? reason.message : String(reason)),
      );
  }, [selectedApplication?.id, me?.roles]);

  async function createProject(event: React.FormEvent) {
    event.preventDefault();
    setCreating(true);
    setError("");
    try {
      const project = await api.createProject({
        name: projectName,
        slug: projectSlug,
      });
      setProjects((items) => [project, ...items]);
      setSelectedID(project.id);
      setProjectName("");
      setProjectSlug("");
      setShowCreate(false);
      await refreshAuditsIfAllowed();
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : String(reason));
    } finally {
      setCreating(false);
    }
  }

  const selectedProject = projects.find((project) => project.id === selectedID);
  const canOperateRelease = Boolean(
    me?.roles.some((role) =>
      ["enterprise_admin", "ops_release", "ops_engineer"].includes(role),
    ),
  );
  const canVerifyRelease = Boolean(me?.roles.includes("test_verifier"));
  const canApproveRelease = Boolean(me?.roles.includes("production_approver"));
  const currentApproval = approvals.find(
    (approval) =>
      approval.release_id === releases[0]?.id && approval.status === "pending",
  );

  async function refreshAuditsIfAllowed() {
    if (
      me?.roles.some((role) =>
        ["enterprise_admin", "audit_viewer"].includes(role),
      )
    ) {
      setAuditEvents(await api.auditEvents());
    }
  }

  async function changeTenant(id: string) {
    setActiveTenant(id);
    setSelectedID("");
    await loadFoundation();
  }

  async function createEnvironment() {
    if (!selectedID) return;
    const name = window.prompt("环境名称", "测试环境");
    const type = window.prompt(
      "环境类型：development / test / staging / production",
      "test",
    ) as Environment["type"] | null;
    if (
      !name ||
      !type ||
      !["development", "test", "staging", "production"].includes(type)
    )
      return;
    await api.createEnvironment(selectedID, { name, type });
    setEnvironments(await api.environments(selectedID));
    await refreshAuditsIfAllowed();
  }

  async function createApplication() {
    if (!selectedID) return;
    const name = window.prompt("应用名称");
    if (!name) return;
    const slug = window.prompt("应用标识", toSlug(name));
    if (!slug) return;
    await api.createApplication({
      project_id: selectedID,
      name,
      slug,
      workload_kind: "Deployment",
    });
    setApplications(await api.applications(selectedID));
    await refreshAuditsIfAllowed();
  }

  async function createViewerRole() {
    const name = window.prompt("自定义角色名称", "项目只读");
    if (!name) return;
    const code = window.prompt("角色标识", toSlug(name));
    if (!code) return;
    await api.createRole({
      name,
      code,
      permissions: [
        { resource: "project", action: "read" },
        { resource: "application", action: "read" },
      ],
    });
    setRoles(await api.roles());
    await refreshAuditsIfAllowed();
  }

  async function registerArtifact() {
    if (!selectedApplication) return;
    const image = window.prompt(
      "不可变镜像（仓库@sha256:digest）",
      "registry.example.test/team/app@sha256:",
    );
    if (!image || !image.includes("@sha256:")) return;
    const [image_repository, digest] = image.split("@", 2);
    await api.createArtifact({
      application_id: selectedApplication.id,
      image_repository,
      image_digest: digest,
    });
    setArtifacts(await api.artifacts(selectedApplication.id));
  }

  async function createRelease() {
    if (
      !selectedApplication ||
      !selectedEnvironment ||
      !artifacts[0] ||
      !placementTargets[0]
    )
      return;
    await api.createRelease({
      application_id: selectedApplication.id,
      environment_id: selectedEnvironment.id,
      artifact_id: artifacts[0].id,
      desired_spec: {
        replicas: 1,
        cpu_millis: 250,
        memory_bytes: 256 * 1024 * 1024,
        placement_target_id: placementTargets[0].id,
        required_capabilities: {},
        workload_kind: selectedApplication.workload_kind,
      },
    });
    setReleases(await api.releases(selectedApplication.id));
  }

  async function refreshReleaseObservation() {
    if (!releases[0]) return;
    setReleaseObservation(await api.releaseObservation(releases[0].id));
  }

  async function advanceRelease(action: "submit" | "execute" | "rollback") {
    if (!releases[0] || !selectedApplication) return;
    setError("");
    try {
      await api.releaseAction(releases[0].id, action);
      const items = await api.releases(selectedApplication.id);
      setReleases(items);
      if (items[0]) {
        setReleaseObservation(await api.releaseObservation(items[0].id));
      }
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : String(reason));
    }
  }

  async function governRelease(action: "pause" | "resume" | "complete") {
    if (!releases[0] || !selectedApplication) return;
    setError("");
    try {
      if (action === "pause") {
        await api.pauseRelease(releases[0].id, "运维暂停发布观察");
      } else if (action === "resume") {
        await api.resumeRelease(releases[0].id);
      } else {
        setReleaseReport(await api.completeRelease(releases[0].id));
      }
      const items = await api.releases(selectedApplication.id);
      setReleases(items);
      if (items[0]) {
        setReleaseObservation(await api.releaseObservation(items[0].id));
      }
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : String(reason));
    }
  }

  async function setOneHourReleaseWindow() {
    if (!releases[0]) return;
    setError("");
    try {
      const start = new Date(Date.now() - 30_000);
      const end = new Date(Date.now() + 60 * 60 * 1000);
      await api.setReleaseWindow(releases[0].id, releases[0].resource_version, {
        start: start.toISOString(),
        end: end.toISOString(),
      });
      if (selectedApplication) {
        setReleases(await api.releases(selectedApplication.id));
      }
      setApprovals(
        me?.roles.includes("enterprise_admin") ? await api.approvals() : [],
      );
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : String(reason));
    }
  }

  async function verifyCurrentRelease(result: "passed" | "failed") {
    if (!releases[0]) return;
    setError("");
    try {
      await api.createTestVerification(releases[0].id, {
        result,
        comment: result === "passed" ? "测试验证通过" : "测试验证未通过",
        evidence: {
          source: "manual-ui",
          recorded_at: new Date().toISOString(),
        },
      });
      setTestVerifications(await api.testVerifications(releases[0].id));
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : String(reason));
    }
  }

  async function decideCurrentApproval(
    approvalID: string,
    decision: "approved" | "rejected",
  ) {
    setError("");
    try {
      await api.decideApproval(approvalID, decision, "企业生产审批");
      setApprovals(await api.approvals());
      if (selectedApplication) {
        setReleases(await api.releases(selectedApplication.id));
      }
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : String(reason));
    }
  }

  async function requestReleaseLogs() {
    if (!releases[0]) return;
    setRequestingLogs(true);
    setError("");
    try {
      const submission = await api.createReleaseLogRequest(releases[0].id, {
        pod_name: releaseObservation?.pods[0]?.name,
        tail_lines: 200,
        since_seconds: 3600,
      });
      for (let attempt = 0; attempt < 20; attempt += 1) {
        const result = await api.releaseLogRequest(
          releases[0].id,
          submission.id,
        );
        setReleaseLog(result);
        if (["succeeded", "failed", "expired"].includes(result.status)) return;
        await new Promise((resolve) => window.setTimeout(resolve, 1000));
      }
      throw new Error("日志请求仍在处理中，请稍后刷新");
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : String(reason));
    } finally {
      setRequestingLogs(false);
    }
  }

  async function createPublicExposure() {
    if (!selectedApplication || !environments[0]) return;
    const fqdn = window.prompt(
      "公网域名：留空自动分配平台子域名；填写自定义域名后需先配置 TXT 验证",
      "",
    );
    if (fqdn === null) return;
    const created = await api.createExposure({
      application_id: selectedApplication.id,
      environment_id: environments[0].id,
      type: "public",
      protocol: "https",
      service_port: 8080,
      ...(fqdn.trim() ? { fqdn: fqdn.trim() } : {}),
    });
    setExposureStatuses((items) => ({
      ...items,
      [created.exposure.id]: {
        exposure: created.exposure,
        domain: created.domain,
      },
    }));
    if (created.domain.ownership_status !== "verified") {
      setExposures(await api.exposures(selectedApplication.id));
      return;
    }
    await publishAndObserveExposure(created.exposure.id);
    setExposures(await api.exposures(selectedApplication.id));
  }

  async function publishAndObserveExposure(exposureID: string) {
    await api.publishExposure(exposureID);
    for (let attempt = 0; attempt < 20; attempt += 1) {
      const status = await api.exposureStatus(exposureID);
      setExposureStatuses((items) => ({
        ...items,
        [exposureID]: status,
      }));
      if (["gateway_ready", "failed"].includes(status.exposure.status)) break;
      await new Promise((resolve) => window.setTimeout(resolve, 1000));
    }
  }

  async function verifyAndPublishExposure(exposureID: string) {
    try {
      await api.verifyDomainOwnership(exposureID);
      await publishAndObserveExposure(exposureID);
      if (selectedApplication) {
        setExposures(await api.exposures(selectedApplication.id));
      }
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : String(reason));
    }
  }

  async function createDataVolume() {
    if (!selectedApplication || !selectedEnvironment) return;
    const profile = storageProfiles.find((item) =>
      item.access_modes.includes("RWO"),
    );
    if (!profile) {
      setError("当前环境没有支持 RWO 的可用存储规格");
      return;
    }
    try {
      const created = await api.createVolume({
        application_id: selectedApplication.id,
        environment_id: selectedEnvironment.id,
        name: `data-${volumes.length + 1}`,
        capacity_bytes: 10 * 1024 * 1024 * 1024,
        access_mode: "RWO",
        mount_path: "/data",
		type: "dynamic",
        storage_profile_id: profile.id,
        retention_policy: "retain",
      });
      await api.provisionVolume(created.id);
		await waitForVolume(created.id);
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : String(reason));
    }
  }

	async function bindExistingDataVolume() {
		if (!selectedApplication || !selectedEnvironment) return;
		const claim = window.prompt("已有 PVC 名称");
		if (!claim) return;
		const accessMode = window.prompt("访问模式：RWO 或 RWX", "RWO")?.toUpperCase();
		if (accessMode !== "RWO" && accessMode !== "RWX") {
			setError("访问模式必须是 RWO 或 RWX");
			return;
		}
		try {
			const created = await api.createVolume({
				application_id: selectedApplication.id,
				environment_id: selectedEnvironment.id,
				name: `existing-${volumes.length + 1}`,
				type: "existing",
				capacity_bytes: 1024 * 1024 * 1024,
				access_mode: accessMode,
				mount_path: "/data",
				existing_claim: claim,
				retention_policy: "retain",
			});
			await api.provisionVolume(created.id);
			await waitForVolume(created.id);
		} catch (reason) {
			setError(reason instanceof Error ? reason.message : String(reason));
		}
	}

	async function waitForVolume(volumeID: string) {
		if (!selectedApplication) return;
		for (let attempt = 0; attempt < 30; attempt += 1) {
			const items = await api.volumes(selectedApplication.id);
			setVolumes(items);
			const current = items.find((item) => item.id === volumeID);
			if (current && ["bound", "failed"].includes(current.status)) return;
			await new Promise((resolve) => window.setTimeout(resolve, 1000));
		}
	}

  async function expandDataVolume(volume: ApplicationVolume) {
    if (!selectedApplication || volume.type !== "dynamic") return;
    const currentGiB = Math.ceil(volume.capacity_bytes / (1024 * 1024 * 1024));
    const requested = window.prompt("扩容后的容量（GiB，只能增大）", String(currentGiB + 1));
    if (!requested) return;
    const gibibytes = Number(requested);
    if (!Number.isInteger(gibibytes) || gibibytes <= currentGiB) {
      setError("扩容容量必须是大于当前容量的整数 GiB；PVC 不支持缩容");
      return;
    }
    try {
      await api.expandVolume(
        volume.id,
        gibibytes * 1024 * 1024 * 1024,
        volume.resource_version,
      );
      for (let attempt = 0; attempt < 120; attempt += 1) {
        const items = await api.volumes(selectedApplication.id);
        setVolumes(items);
        const current = items.find((item) => item.id === volume.id);
        if (current && ["succeeded", "failed"].includes(current.expansion_status)) return;
        await new Promise((resolve) => window.setTimeout(resolve, 1000));
      }
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : String(reason));
    }
  }

  async function detachDataVolume(volume: ApplicationVolume) {
    if (!selectedApplication) return;
    if (!window.confirm(`解绑卷 ${volume.name}？现有发布不变，后续发布将不再挂载，PVC 会保留。`)) return;
    try {
      await api.detachVolume(volume.id, volume.resource_version);
      setVolumes(await api.volumes(selectedApplication.id));
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : String(reason));
    }
  }

  async function permanentlyDeleteDataVolume(volume: ApplicationVolume) {
    if (!selectedApplication || volume.type !== "dynamic") return;
    const confirmation = window.prompt(`永久删除 PVC。请输入卷名 ${volume.name} 确认：`);
    if (confirmation !== volume.name) {
      setError("确认名称不匹配，未执行永久删除");
      return;
    }
    try {
      await api.deleteVolume(volume.id, confirmation, volume.resource_version);
      for (let attempt = 0; attempt < 60; attempt += 1) {
        const items = await api.volumes(selectedApplication.id);
        setVolumes(items);
        const current = items.find((item) => item.id === volume.id);
        if (current && ["deleted", "detached"].includes(current.status)) return;
        await new Promise((resolve) => window.setTimeout(resolve, 1000));
      }
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : String(reason));
    }
  }

  async function issueRegistrationToken() {
    if (!clusters[0]) return;
    const label = window.prompt("注册 Token 标签", `${clusters[0].name}-agent`);
    if (!label) return;
    const issued = await api.issueRegistrationToken(clusters[0].id, {
      label,
      ttl_seconds: 900,
    });
    setRegistrationTokens(await api.registrationTokens(clusters[0].id));
    window.alert(
      `请立即复制一次性 Token：\n\n${issued.token || "已签发；重复请求不会再次返回明文"}`,
    );
  }

  async function sendAgentPing() {
    if (!clusters[0] || !agentConnections[0]) return;
    await api.createAgentCommand(
      clusters[0].id,
      agentConnections[0].agent_id,
      "ping.v1",
    );
    setAgentCommands(await api.agentCommands(clusters[0].id));
  }

  return (
    <div className="shell">
      <aside className="sidebar">
        <div className="brand">
          <span className="brandMark">K</span>
          <span>KubePilot</span>
        </div>
        <div className="tenantSwitch">
          <small>当前企业</small>
          <select
            aria-label="当前企业"
            value={me?.tenant.id || ""}
            onChange={(event) => void changeTenant(event.target.value)}
          >
            {me?.tenants?.map((tenant) => (
              <option key={tenant.id} value={tenant.id}>
                {tenant.name}
              </option>
            ))}
          </select>
        </div>
        <nav>
          <a className="active" href="#overview">
            <span>▦</span>交付概览
          </a>
          <a href="#applications">
            <span>◇</span>应用管理
          </a>
          <a href="#releases">
            <span>↗</span>发布中心
          </a>
          <a href="#environments">
            <span>◎</span>环境与区域
          </a>
          <a href="#audit">
            <span>≡</span>审计记录
          </a>
        </nav>
        <div className="sidebarBottom">
          <span className="statusDot" />
          控制面服务正常
        </div>
      </aside>

      <main className="workspace">
        <header className="topbar">
          <div>
            <span className="eyebrow">企业应用交付平台</span>
            <h1>交付概览</h1>
          </div>
          <div className="identity">
            <span className="avatar">
              {me?.user.display_name?.slice(0, 1) || "用"}
            </span>
            <div>
              <strong>{me?.user.display_name || "开发用户"}</strong>
              <small>
                {me?.roles.map((role) => roleNames[role] || role).join("、") ||
                  "载入角色…"}
              </small>
            </div>
          </div>
        </header>

        {error && (
          <div className="alert">
            <span>{error}</span>
            <button onClick={() => void loadFoundation()}>重试</button>
          </div>
        )}

        <section className="hero" id="overview">
          <div>
            <span className="phase">Sprint 1 · 领域底座</span>
            <h2>从一个项目开始交付应用</h2>
            <p>
              项目隔离企业内的应用、测试与生产环境。集群由平台方统一管理，企业只需关注应用发布。
            </p>
          </div>
          <button className="primary" onClick={() => setShowCreate(true)}>
            ＋ 新建项目
          </button>
        </section>

        <section className="metrics">
          <article>
            <span>项目</span>
            <strong>{projects.length}</strong>
            <small>当前企业可见</small>
          </article>
          <article>
            <span>应用</span>
            <strong>{applications.length}</strong>
            <small>当前所选项目</small>
          </article>
          <article>
            <span>环境</span>
            <strong>{environments.length}</strong>
            <small>测试 / 生产隔离</small>
          </article>
          <article>
            <span>待审批发布</span>
            <strong>
              {
                releases.filter(
                  (release) => release.status === "awaiting_approval",
                ).length
              }
            </strong>
            <small>职责分离审批</small>
          </article>
        </section>

        <div className="contentGrid">
          <section className="panel projectsPanel">
            <div className="panelHead">
              <div>
                <h3>项目空间</h3>
                <p>选择项目查看它的环境和应用</p>
              </div>
              <span>{projects.length} 个</span>
            </div>
            {loading ? (
              <div className="empty">正在读取租户数据…</div>
            ) : projects.length === 0 ? (
              <div className="empty">
                <strong>还没有项目</strong>
                <span>新建项目后即可配置测试与生产环境。</span>
              </div>
            ) : (
              <div className="projectList">
                {projects.map((project) => (
                  <button
                    key={project.id}
                    className={
                      selectedID === project.id
                        ? "project activeProject"
                        : "project"
                    }
                    onClick={() => setSelectedID(project.id)}
                  >
                    <span className="projectIcon">
                      {project.name.slice(0, 1)}
                    </span>
                    <span>
                      <strong>{project.name}</strong>
                      <small>{project.slug}</small>
                    </span>
                    <i>
                      {project.status === "active" ? "运行中" : project.status}
                    </i>
                  </button>
                ))}
              </div>
            )}
          </section>

          <section className="panel detailPanel">
            <div className="panelHead">
              <div>
                <h3>{selectedProject?.name || "项目详情"}</h3>
                <p>
                  {selectedProject
                    ? `标识：${selectedProject.slug}`
                    : "请选择或创建一个项目"}
                </p>
              </div>
            </div>
            <div className="sectionLabel applicationTitle">
              <span>环境</span>
              <button
                disabled={!selectedID}
                onClick={() => void createEnvironment()}
              >
                ＋ 创建环境
              </button>
            </div>
            <div className="environmentRow">
              {environments.length ? (
                environments.map((environment) => (
                  <div
                    className={`environment ${environment.type}`}
                    key={environment.id}
                  >
                    <span>{environmentLabel(environment.type)}</span>
                    <strong>{environment.name}</strong>
                    <small>
                      ●{" "}
                      {environment.status === "active"
                        ? "可发布"
                        : environment.status}
                    </small>
                  </div>
                ))
              ) : (
                <div className="inlineEmpty">
                  暂无环境，环境创建接口已经就绪。
                </div>
              )}
            </div>
            <div className="sectionLabel applicationTitle">
              <span>应用</span>
              <button
                disabled={!selectedID}
                onClick={() => void createApplication()}
              >
                ＋ 创建应用
              </button>
            </div>
            {applications.length ? (
              <table>
                <thead>
                  <tr>
                    <th>应用</th>
                    <th>工作负载</th>
                    <th>状态</th>
                  </tr>
                </thead>
                <tbody>
                  {applications.map((application) => (
                    <tr key={application.id}>
                      <td>
                        <strong>{application.name}</strong>
                        <small>{application.slug}</small>
                      </td>
                      <td>{application.workload_kind}</td>
                      <td>
                        <span className="healthy">● 正常</span>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            ) : (
              <div className="inlineEmpty">
                当前项目还没有应用。应用发布流程将在后续 Sprint 接入。
              </div>
            )}
          </section>
        </div>

        <section className="panel auditPanel" id="releases">
          <div className="panelHead">
            <div>
              <h3>应用交付工作台</h3>
              <p>
                {selectedApplication
                  ? `${selectedApplication.name} · 制品、发布、域名和卷`
                  : "先在当前项目创建一个应用"}
              </p>
            </div>
            <div className="toolbar">
              <button
                disabled={!selectedApplication}
                onClick={() => void registerArtifact()}
              >
                登记制品
              </button>
              <button
                disabled={
                  !artifacts.length ||
                  !environments.length ||
                  !placementTargets.length
                }
                onClick={() => void createRelease()}
              >
                创建发布
              </button>
            </div>
          </div>
          <div className="memberGrid">
            <div>
              <div className="sectionLabel">不可变制品</div>
              {artifacts.length ? (
                artifacts.map((artifact) => (
                  <div className="memberRow" key={artifact.id}>
                    <strong>{artifact.image_repository}</strong>
                    <small>{artifact.image_digest.slice(0, 24)}…</small>
                    <span>{artifact.test_status}</span>
                  </div>
                ))
              ) : (
                <div className="inlineEmpty">
                  CI Bot 只登记 sha256 摘要，不能直接发布。
                </div>
              )}
            </div>
            <div>
              <div className="sectionLabel">发布记录</div>
              {releases.length ? (
                releases.map((release) => (
                  <div className="memberRow" key={release.id}>
                    <strong>Revision {release.revision}</strong>
                    <small>{release.strategy}</small>
                    <span>{release.status}</span>
                  </div>
                ))
              ) : (
                <div className="inlineEmpty">测试发布后才可进入生产审批。</div>
              )}
            </div>
          </div>
          <div className="releaseObservation" aria-label="发布观察与日志">
            <div className="sectionLabel">
              <span>最新发布观察</span>
              <div className="toolbar">
                {canOperateRelease &&
                selectedEnvironment?.type === "production" &&
                ["draft", "awaiting_approval", "ready"].includes(
                  releases[0]?.status || "",
                ) ? (
                  <button onClick={() => void setOneHourReleaseWindow()}>
                    设置 1 小时窗口
                  </button>
                ) : null}
                {canOperateRelease && releases[0]?.status === "draft" ? (
                  <button onClick={() => void advanceRelease("submit")}>
                    提交发布
                  </button>
                ) : null}
                {canOperateRelease && releases[0]?.status === "ready" ? (
                  <button onClick={() => void advanceRelease("execute")}>
                    执行发布
                  </button>
                ) : null}
                {canOperateRelease &&
                [
                  "deploying",
                  "observing",
                  "failed",
                  "succeeded",
                  "paused",
                ].includes(releases[0]?.status || "") ? (
                  <button onClick={() => void advanceRelease("rollback")}>
                    回滚到上一成功版本
                  </button>
                ) : null}
                {canOperateRelease &&
                ["deploying", "observing"].includes(
                  releases[0]?.status || "",
                ) ? (
                  <button onClick={() => void governRelease("pause")}>
                    暂停发布
                  </button>
                ) : null}
                {canOperateRelease && releases[0]?.status === "paused" ? (
                  <button onClick={() => void governRelease("resume")}>
                    继续发布
                  </button>
                ) : null}
                {canOperateRelease &&
                releases[0]?.status === "observing" &&
                (releaseObservation?.metrics.ready_replicas || 0) >=
                  (releaseObservation?.metrics.desired_replicas || 1) ? (
                  <button onClick={() => void governRelease("complete")}>
                    完成观察
                  </button>
                ) : null}
                <button
                  disabled={!releases[0]}
                  onClick={() => void refreshReleaseObservation()}
                >
                  刷新状态
                </button>
                <button
                  disabled={!releases[0] || requestingLogs}
                  onClick={() => void requestReleaseLogs()}
                >
                  {requestingLogs ? "读取中…" : "获取最近日志"}
                </button>
              </div>
            </div>
            {releaseObservation ? (
              <div className="observationGrid">
                <div>
                  <strong>
                    {releaseObservation.metrics.ready_replicas}/
                    {releaseObservation.metrics.desired_replicas} Ready
                  </strong>
                  <small>
                    Pod {releaseObservation.metrics.ready_pods}/
                    {releaseObservation.metrics.pod_count} · 重启{" "}
                    {releaseObservation.metrics.container_restarts}
                  </small>
                </div>
                <div>
                  <strong>{releaseObservation.status}</strong>
                  <small>
                    {releaseObservation.events.length
                      ? `${releaseObservation.events.length} 条 Kubernetes Event`
                      : "暂无异常 Event"}
                  </small>
                  {releaseObservation.events.slice(0, 3).map((event) => (
                    <small key={`${event.name}-${event.resource_version}`}>
                      {String(event.summary.type || "Normal")} ·{" "}
                      {String(event.summary.reason || "Observed")}
                    </small>
                  ))}
                </div>
                <div>
                  <strong>
                    测试验证 · {testVerifications[0]?.result || "pending"}
                  </strong>
                  <small>
                    {testVerifications[0]
                      ? `证据有效至 ${new Date(testVerifications[0].expires_at).toLocaleString()}`
                      : "生产提交前必须由测试角色记录证据"}
                  </small>
                  {canVerifyRelease && releases[0]?.status === "draft" ? (
                    <div className="toolbar compactActions">
                      <button
                        onClick={() => void verifyCurrentRelease("passed")}
                      >
                        验证通过
                      </button>
                      <button
                        onClick={() => void verifyCurrentRelease("failed")}
                      >
                        验证失败
                      </button>
                    </div>
                  ) : null}
                </div>
                <div>
                  <strong>
                    生产审批 · {currentApproval?.status || "无待审批"}
                  </strong>
                  <small>审批与申请、执行身份必须分离</small>
                  {canApproveRelease && currentApproval ? (
                    <div className="toolbar compactActions">
                      <button
                        onClick={() =>
                          void decideCurrentApproval(
                            currentApproval.id,
                            "approved",
                          )
                        }
                      >
                        批准
                      </button>
                      <button
                        onClick={() =>
                          void decideCurrentApproval(
                            currentApproval.id,
                            "rejected",
                          )
                        }
                      >
                        驳回
                      </button>
                    </div>
                  ) : null}
                </div>
              </div>
            ) : (
              <div className="inlineEmpty">
                发布执行后显示工作负载与 Pod 状态。
              </div>
            )}
            {releaseLog ? (
              <div className="logResult">
                <small>
                  {releaseLog.status} · {releaseLog.pod_name || "等待选择 Pod"}{" "}
                  · {releaseLog.lines} 行
                  {releaseLog.truncated ? "（已截断）" : ""}
                </small>
                <pre>
                  {releaseLog.logs || releaseLog.error_code || "暂无日志输出"}
                </pre>
              </div>
            ) : null}
            {releaseReport ? (
              <div className="logResult" aria-label="不可变发布报告">
                <small>
                  发布报告 · {releaseReport.result} · 校验和
                  {releaseReport.checksum_valid ? "有效" : "异常"}
                </small>
                <pre>{releaseReport.checksum}</pre>
              </div>
            ) : null}
          </div>
          <div className="memberGrid">
            <div>
              <div className="sectionLabel">可售部署目标</div>
              {placementTargets.length ? (
                placementTargets.map((target) => (
                  <div className="memberRow" key={target.id}>
                    <strong>{target.region}</strong>
                    <small>
                      可用 {target.available.cpu_millis}m CPU ·{" "}
                      {target.available.replicas} 副本
                    </small>
                    <span>{target.status}</span>
                  </div>
                ))
              ) : (
                <div className="inlineEmpty">
                  当前资源申请没有匹配的区域容量。
                </div>
              )}
            </div>
            <div>
              <div className="sectionLabel">环境套餐配额</div>
              {quota ? (
                <div className="memberRow">
                  <strong>
                    {quota.used.cpu_millis}m / {quota.limit.cpu_millis}m CPU
                  </strong>
                  <small>
                    {quota.used.replicas} / {quota.limit.replicas} 副本已预留
                  </small>
                  <span>版本 {quota.resource_version}</span>
                </div>
              ) : (
                <div className="inlineEmpty">
                  平台运营尚未为该环境配置套餐配额。
                </div>
              )}
            </div>
          </div>
          <div className="panelHead compact">
            <div>
              <h3>网络与持久化</h3>
              <p>公网只展示域名；普通应用数据通过 PVC 保留。</p>
            </div>
            <div className="toolbar">
              <button
                disabled={!selectedApplication || !environments.length}
                onClick={() => void createPublicExposure()}
              >
                绑定域名
              </button>
              <button
                disabled={
                  !selectedApplication ||
                  !environments.length ||
                  !storageProfiles.some((profile) =>
                    profile.access_modes.includes("RWO"),
                  )
                }
                onClick={() => void createDataVolume()}
              >
                添加卷
              </button>
				<button
					disabled={!selectedApplication || !environments.length}
					onClick={() => void bindExistingDataVolume()}
				>
					绑定已有 PVC
				</button>
            </div>
          </div>
          <div className="memberGrid">
            <div>
              <div className="sectionLabel">入口</div>
              {exposures.length ? (
                exposures.map((exposure) => (
                  <div className="memberRow" key={exposure.id}>
                    <strong>
                      {exposure.type} / {exposure.protocol}
                    </strong>
                    <small>
                      {exposureStatuses[exposure.id]?.domain.fqdn ||
                        `Service ${exposure.service_port}`}
                    </small>
                    {exposureStatuses[exposure.id] ? (
                      <>
                        <small>
                          所有权{" "}
                          {
                            exposureStatuses[exposure.id].domain
                              .ownership_status
                          }{" "}
                          · DNS{" "}
                          {exposureStatuses[exposure.id].domain.dns_status} ·
                          TLS {exposureStatuses[exposure.id].domain.tls_status}{" "}
                          · Gateway{" "}
                          {exposureStatuses[exposure.id].domain.gateway_status}{" "}
                          · Backend{" "}
                          {exposureStatuses[exposure.id].domain.backend_status}
                        </small>
                        {exposureStatuses[exposure.id].domain
                          .ownership_status === "pending" ? (
                          <small>
                            TXT{" "}
                            {
                              exposureStatuses[exposure.id].domain
                                .verification_record_name
                            }{" "}
                            ={" "}
                            {
                              exposureStatuses[exposure.id].domain
                                .verification_record_value
                            }{" "}
                            <button
                              onClick={() =>
                                void verifyAndPublishExposure(exposure.id)
                              }
                            >
                              验证并发布
                            </button>
                          </small>
                        ) : null}
                        {exposureStatuses[exposure.id].exposure.status ===
                        "reconciling" ? (
                          <small>
                            控制器条件尚未就绪。{" "}
                            <button
                              onClick={() =>
                                void publishAndObserveExposure(exposure.id)
                              }
                            >
                              重新同步 Gateway/TLS
                            </button>
                          </small>
                        ) : null}
                        <small>
                          {(["dns", "tls", "gateway", "backend"] as const).map(
                            (dimension) => {
                              const domain =
                                exposureStatuses[exposure.id].domain;
                              const detail = domain.diagnostics?.[dimension] as
                                Record<string, unknown> | undefined;
                              const status = {
                                dns: domain.dns_status,
                                tls: domain.tls_status,
                                gateway: domain.gateway_status,
                                backend: domain.backend_status,
                              }[dimension];
                              return (
                                <span key={dimension}>
                                  {dimension.toUpperCase()} {status}
                                  {typeof detail?.reason === "string"
                                    ? ` · ${detail.reason}`
                                    : ""}{" "}
                                </span>
                              );
                            },
                          )}
                        </small>
                      </>
                    ) : null}
                    <span>{exposure.status}</span>
                  </div>
                ))
              ) : (
                <div className="inlineEmpty">尚未配置公网或内网入口。</div>
              )}
            </div>
            <div>
              <div className="sectionLabel">应用卷</div>
              {volumes.length ? (
                volumes.map((volume) => (
                  <div className="memberRow" key={volume.id}>
                    <strong>{volume.name}</strong>
                    <small>
                      {volume.access_mode} · {volume.mount_path} ·{" "}
											{volume.type === "existing"
												? `已有 PVC ${volume.existing_claim || ""}`
												: storageProfiles.find(
                        (profile) => profile.id === volume.storage_profile_id,
												)?.display_name || "存储规格不可用"}
					</small>
					<small>
						容量 {(volume.observed_capacity_bytes || volume.capacity_bytes) / (1024 * 1024 * 1024)} GiB
						{volume.expansion_status !== "idle" ? ` · 扩容 ${volume.expansion_status}` : ""}
						{canOperateRelease &&
						volume.type === "dynamic" &&
						volume.status === "bound" &&
						storageProfiles.find((profile) => profile.id === volume.storage_profile_id)?.allow_expansion ? (
							<button onClick={() => void expandDataVolume(volume)}>扩容</button>
						) : null}
					</small>
					<span>
						{volume.status}
						{volume.status === "bound" ? " · 下次发布挂载" : ""}
						{canOperateRelease && volume.status === "bound" ? (
							<button onClick={() => void detachDataVolume(volume)}>解绑并保留</button>
						) : null}
						{canOperateRelease && volume.status === "detached" && volume.type === "dynamic" ? (
							<button onClick={() => void permanentlyDeleteDataVolume(volume)}>永久删除</button>
						) : null}
					</span>
                  </div>
                ))
              ) : (
                <div className="inlineEmpty">
                  默认 Retain，永久删除需要再次确认。
                </div>
              )}
            </div>
          </div>
        </section>

        <section className="panel auditPanel" id="audit">
          <div className="panelHead">
            <div>
              <h3>最近审计</h3>
              <p>企业内写操作按请求 ID 留痕，开发人员可按角色只读查看</p>
            </div>
            <span>{auditEvents.length} 条</span>
          </div>
          {auditEvents.length ? (
            <div className="auditList">
              {auditEvents.map((event) => (
                <div className="auditItem" key={event.id}>
                  <span
                    className={
                      event.result === "success"
                        ? "auditSuccess"
                        : "auditFailed"
                    }
                  >
                    {event.result === "success" ? "✓" : "!"}
                  </span>
                  <div>
                    <strong>{event.action}</strong>
                    <small>
                      {event.resource_type} · {event.request_id}
                    </small>
                  </div>
                  <time>
                    {new Date(event.occurred_at).toLocaleString("zh-CN")}
                  </time>
                </div>
              ))}
            </div>
          ) : (
            <div className="inlineEmpty">
              暂无审计记录。创建项目后会立即生成审计与领域事件。
            </div>
          )}
        </section>
        {me?.roles.includes("enterprise_admin") && (
          <section className="panel auditPanel" id="members">
            <div className="panelHead">
              <div>
                <h3>成员与角色</h3>
                <p>权限由服务端租户、项目和环境作用域强制执行</p>
              </div>
              <button
                className="primary"
                onClick={() => void createViewerRole()}
              >
                ＋ 自定义角色
              </button>
            </div>
            <div className="memberGrid">
              <div>
                <div className="sectionLabel">成员</div>
                {members.map((member) => (
                  <div className="memberRow" key={member.user_id}>
                    <strong>{member.display_name}</strong>
                    <small>{member.email}</small>
                    <span>{member.roles.join("、") || "未绑定角色"}</span>
                  </div>
                ))}
              </div>
              <div>
                <div className="sectionLabel">角色</div>
                {roles.map((role) => (
                  <div className="memberRow" key={role.id}>
                    <strong>{role.name}</strong>
                    <small>{role.code}</small>
                    <span>{role.permissions.length} 项权限</span>
                  </div>
                ))}
              </div>
            </div>
          </section>
        )}
        {me?.roles.includes("platform_admin") && (
          <section className="panel auditPanel" id="operations">
            <div className="panelHead">
              <div>
                <h3>平台运营</h3>
                <p>
                  集群和 Agent 注册由平台方管理，企业租户不会看到真实主机和
                  kubeconfig。
                </p>
              </div>
              <div className="toolbar">
                <button
                  disabled={!agentConnections.length}
                  onClick={() => void sendAgentPing()}
                >
                  连接诊断
                </button>
                <button
                  className="primary"
                  disabled={!clusters.length}
                  onClick={() => void issueRegistrationToken()}
                >
                  ＋ 签发 Agent Token
                </button>
              </div>
            </div>
            <div className="memberGrid">
              <div>
                <div className="sectionLabel">集群</div>
                {clusters.map((cluster) => (
                  <div className="memberRow" key={cluster.id}>
                    <strong>{cluster.name}</strong>
                    <small>
                      {cluster.distribution} · {cluster.kubernetes_version}
                    </small>
                    <span>{cluster.status}</span>
                  </div>
                ))}
              </div>
              <div>
                <div className="sectionLabel">Token 状态</div>
                {registrationTokens.map((token) => (
                  <div className="memberRow" key={token.id}>
                    <strong>{token.label || "未命名"}</strong>
                    <small>
                      有效期至{" "}
                      {new Date(token.expires_at).toLocaleString("zh-CN")}
                    </small>
                    <span>
                      {token.revoked_at
                        ? "已撤销"
                        : token.used_at
                          ? "已使用"
                          : "待兑换"}
                    </span>
                  </div>
                ))}
                <div className="sectionLabel">Agent 连接</div>
                {agentConnections.length ? (
                  agentConnections.map((agent) => (
                    <div className="memberRow" key={agent.id}>
                      <strong>{agent.agent_id}</strong>
                      <small>
                        {agent.kubernetes_version || "Kubernetes 未上报"} · Seq{" "}
                        {agent.last_sequence}
                      </small>
                      <span>{agent.status}</span>
                    </div>
                  ))
                ) : (
                  <div className="inlineEmpty">暂无已注册 Agent。</div>
                )}
                <div className="sectionLabel">最近命令</div>
                {agentCommands.slice(0, 3).map((command) => (
                  <div className="memberRow" key={command.id}>
                    <strong>{command.type}</strong>
                    <small>投递 {command.delivery_attempts} 次</small>
                    <span>{command.status}</span>
                  </div>
                ))}
                <div className="sectionLabel">资源摘要</div>
                {clusterResources.length ? (
                  clusterResources.slice(0, 8).map((resource) => (
                    <div
                      className="memberRow"
                      key={`${resource.kind}/${resource.namespace}/${resource.name}`}
                    >
                      <strong>
                        {resource.kind} · {resource.name}
                      </strong>
                      <small>
                        {resource.namespace || "集群级"} · rv{" "}
                        {resource.resource_version}
                      </small>
                      <span>
                        {resource.deleted
                          ? "已删除"
                          : JSON.stringify(resource.summary)}
                      </span>
                    </div>
                  ))
                ) : (
                  <div className="inlineEmpty">暂无资源摘要。</div>
                )}
              </div>
            </div>
          </section>
        )}
      </main>

      {showCreate && (
        <div
          className="modalBackdrop"
          onMouseDown={() => !creating && setShowCreate(false)}
        >
          <form
            className="modal"
            onSubmit={createProject}
            onMouseDown={(event) => event.stopPropagation()}
          >
            <div className="modalHead">
              <div>
                <span className="phase">项目空间</span>
                <h2>新建项目</h2>
                <p>项目名称面向团队展示，项目标识用于 API 和资源命名。</p>
              </div>
              <button
                type="button"
                className="close"
                onClick={() => setShowCreate(false)}
              >
                ×
              </button>
            </div>
            <label>
              项目名称
              <input
                autoFocus
                value={projectName}
                onChange={(event) => {
                  setProjectName(event.target.value);
                  if (!projectSlug) setProjectSlug(toSlug(event.target.value));
                }}
                placeholder="例如：支付平台"
                required
              />
            </label>
            <label>
              项目标识
              <input
                value={projectSlug}
                onChange={(event) => setProjectSlug(toSlug(event.target.value))}
                placeholder="例如：payment-platform"
                pattern="[a-z0-9][a-z0-9-]{1,61}[a-z0-9]"
                required
              />
              <small>3～63 位小写字母、数字或连字符</small>
            </label>
            <div className="modalActions">
              <button type="button" onClick={() => setShowCreate(false)}>
                取消
              </button>
              <button className="primary" disabled={creating}>
                {creating ? "正在创建…" : "创建项目"}
              </button>
            </div>
          </form>
        </div>
      )}
    </div>
  );
}
