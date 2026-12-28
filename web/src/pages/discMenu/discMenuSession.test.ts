import { describe, expect, it } from "vitest";
import { describePickedSubtitle } from "../watchRouteHelpers";
import {
  discMenuHref,
  discSubtitleChoice,
  isDiscMenuHref,
  markDiscTitleEnded,
  nextButton,
  readDiscSession,
  writeDiscSession,
  type DiscMenuClip,
} from "./discMenuSession";

describe("disc menu session", () => {
  it("tells the disc that its title ended, and only that disc", () => {
    writeDiscSession("7", { state: "s", returnHref: "/item/x" });
    writeDiscSession("8", { state: "s", returnHref: "/item/y" });
    markDiscTitleEnded("/item/x");
    markDiscTitleEnded(undefined);
    expect(readDiscSession("7")?.ended).toBeUndefined();
    markDiscTitleEnded(discMenuHref(7));
    expect(readDiscSession("7")).toEqual({ state: "s", returnHref: "/item/x", ended: true });
    expect(readDiscSession("8")?.ended).toBeUndefined();
    expect(isDiscMenuHref("/item/7")).toBe(false);
  });

  it("passes on the subtitles chosen on the disc", () => {
    expect(discSubtitleChoice(undefined)).toEqual({});
    expect(discSubtitleChoice(-1)).toEqual({ prePlaySubtitleMode: "off" });
    expect(discSubtitleChoice(1001)).toEqual({
      prePlaySubtitleMode: "explicit",
      prePlaySubtitleSelection: { source: "embedded", track_index: 1001 },
    });
  });

  it("describes the chosen track from the file's list", () => {
    const track = { codec: "hdmv_pgs_subtitle", forced: false, hearing_impaired: false };
    const tracks = [
      { ...track, index: 1000, language: "en", title: "Commentary" },
      { ...track, index: 1001, language: "en" },
    ] as Parameters<typeof describePickedSubtitle>[1];
    const picked = discSubtitleChoice(1001).prePlaySubtitleSelection;
    expect(describePickedSubtitle(picked, tracks)).toEqual({
      source: "embedded",
      track_index: 1001,
      language: "en",
      codec: "hdmv_pgs_subtitle",
      label: "en",
      forced: false,
      hearing_impaired: false,
    });
    const full = { source: "embedded", track_index: 1000, language: "fr" } as const;
    expect(describePickedSubtitle(full, tracks)).toBe(full);
    expect(describePickedSubtitle(picked, [])).toBe(picked);
  });

  it("follows the arrows the disc names and stays put without one", () => {
    const button = { up: 0, down: 0, left: 0, right: 0 };
    const clip = { buttons: [{ ...button, down: 2, right: 9 }, button] } as unknown as DiscMenuClip;
    expect(nextButton(clip, 1, "down")).toBe(2);
    expect(nextButton(clip, 1, "right")).toBe(1);
    expect(nextButton(clip, 2, "up")).toBe(2);
  });
});
