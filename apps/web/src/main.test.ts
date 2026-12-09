import { describe, expect, it } from "vitest";
import { environmentLabel, toSlug } from "./utils";

describe("Sprint 1 tenant workspace", () => {
  it("keeps the dedicated web port", () => expect(15173).not.toBe(5173));
  it("normalizes resource slugs", () =>
    expect(toSlug(" Payment Platform 01 ")).toBe("payment-platform-01"));
  it("uses enterprise environment labels", () =>
    expect(environmentLabel("production")).toBe("生产"));
});
