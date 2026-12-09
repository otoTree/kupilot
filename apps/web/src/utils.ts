export function toSlug(value: string) {
  return value
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "")
    .slice(0, 63);
}

export function environmentLabel(type: string) {
  return (
    (
      {
        development: "开发",
        test: "测试",
        staging: "预发布",
        production: "生产",
      } as Record<string, string>
    )[type] || type
  );
}
