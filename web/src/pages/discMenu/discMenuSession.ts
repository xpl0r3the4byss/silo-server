import type { components } from "@/api/v2/schema";
import type { PrePlaySubtitleSelection } from "@/player/types";

export type DiscMenu = components["schemas"]["DiscMenu"];
export type DiscMenuClip = components["schemas"]["DiscMenuClip"];
export type DiscMenuButton = components["schemas"]["DiscMenuButton"];

/**
 * What a disc remembers while one of its titles plays in the ordinary player,
 * kept for this tab so that leaving the title returns to the disc.
 */
interface DiscSession {
  state: string;
  returnHref: string;
  /** The title played to its end, rather than being left. */
  ended?: boolean;
}

const PATH = "/disc/";
const storageKey = (fileId: string) => `silo.disc-menu.${fileId}`;

export function discMenuHref(fileId: number | string): string {
  return `${PATH}${encodeURIComponent(String(fileId))}`;
}

export function isDiscMenuHref(href: string | undefined): boolean {
  return href?.startsWith(PATH) ?? false;
}

export function readDiscSession(fileId: string): DiscSession | null {
  try {
    const raw = sessionStorage.getItem(storageKey(fileId));
    return raw ? (JSON.parse(raw) as DiscSession) : null;
  } catch {
    return null;
  }
}

export function writeDiscSession(fileId: string, session: DiscSession | null) {
  try {
    if (session) sessionStorage.setItem(storageKey(fileId), JSON.stringify(session));
    else sessionStorage.removeItem(storageKey(fileId));
  } catch {
    // Without storage the disc starts over after a title.
  }
}

/** Tells the disc a title returns to that the title has ended. */
export function markDiscTitleEnded(returnHref: string | undefined) {
  if (!returnHref || !isDiscMenuHref(returnHref)) return;
  const fileId = decodeURIComponent(returnHref.slice(PATH.length));
  const session = readDiscSession(fileId);
  if (session) writeDiscSession(fileId, { ...session, ended: true });
}

export type Direction = "up" | "down" | "left" | "right";

/** The button an arrow key leads to: the one the disc names, or none. */
export function nextButton(clip: DiscMenuClip, selected: number, direction: Direction): number {
  const target = clip.buttons[selected - 1]?.[direction] ?? 0;
  return target >= 1 && target <= clip.buttons.length ? target : selected;
}

/** The player's subtitle settings for the track chosen in the disc's menus. */
export function discSubtitleChoice(trackIndex: number | undefined): {
  prePlaySubtitleMode?: "off" | "explicit";
  prePlaySubtitleSelection?: PrePlaySubtitleSelection;
} {
  if (trackIndex === undefined) return {};
  if (trackIndex < 0) return { prePlaySubtitleMode: "off" };
  return {
    prePlaySubtitleMode: "explicit",
    prePlaySubtitleSelection: { source: "embedded", track_index: trackIndex },
  };
}
