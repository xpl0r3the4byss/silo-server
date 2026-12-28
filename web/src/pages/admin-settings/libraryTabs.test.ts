import { describe, expect, it } from "vitest";

import { joinLibraryTabs, librariesFor, moveTab, parseLibraryTabs } from "./libraryTabs";

const tabs = [
  { title: "DVDs", library_ids: [1] },
  { title: "Movies", library_ids: [2, 3] },
];

describe("library tabs", () => {
  it("round-trips the stored form and shows a broken one as empty", () => {
    expect(parseLibraryTabs(joinLibraryTabs(tabs))).toEqual(tabs);
    expect(joinLibraryTabs([])).toBe("");
    expect(parseLibraryTabs("{")).toEqual([]);
    expect(parseLibraryTabs('{"title":"x"}')).toEqual([]);
  });

  it("moves a tab and stops at the ends", () => {
    expect(moveTab(tabs, 1, -1).map((tab) => tab.title)).toEqual(["Movies", "DVDs"]);
    expect(moveTab(tabs, 0, -1)).toBe(tabs);
  });

  it("offers a library to one tab only", () => {
    expect(librariesFor(tabs, 0, [1, 2, 3, 4])).toEqual([1, 4]);
  });
});
