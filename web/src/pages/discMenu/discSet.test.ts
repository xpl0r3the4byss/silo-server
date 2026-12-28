import { describe, expect, it } from "vitest";
import { discDetail, discTitle } from "./discSet";

describe("a disc of a set", () => {
  it("is named by its number and what it holds", () => {
    const disc = {
      number: 2,
      label: "Theatrical Cut",
      file_id: 7,
      duration_seconds: 7394,
      extra_count: 5,
    };
    expect(discTitle(disc)).toBe("Disc 2: Theatrical Cut");
    expect(discDetail(disc)).toContain("5 special features");
    expect(discTitle({ number: 3, file_id: 8 })).toBe("Disc 3");
    expect(discDetail({ number: 3, file_id: 8 })).toBe("");
  });
});
