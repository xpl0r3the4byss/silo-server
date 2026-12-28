/** The server setting that groups libraries into navigation tabs. */
export const LIBRARY_TABS_KEY = "ui.library_tabs";

/** The editor's words. Not in the shared translation catalog yet. */
export const LIBRARY_TABS_TEXT = {
  group: "Apple TV tabs",
  about:
    "Each tab opens its library, or a page of its libraries when it has several. With no tabs here, the app makes one for each kind of library.",
  name: "Name",
  choose: "Choose libraries",
  add: "Add tab",
  unnamed: (index: number) => `Tab ${index + 1}`,
  nameOf: (index: number) => `Name of tab ${index + 1}`,
  library: (id: string) => `Library ${id}`,
  moveLeft: (tab: string) => `Move ${tab} left`,
  moveRight: (tab: string) => `Move ${tab} right`,
  remove: (tab: string) => `Remove ${tab}`,
};

export interface LibraryTab {
  title: string;
  library_ids: number[];
}

/** Reads the setting. Anything unreadable shows as no tabs. */
export function parseLibraryTabs(value: string): LibraryTab[] {
  if (!value) return [];
  try {
    const tabs: unknown = JSON.parse(value);
    return Array.isArray(tabs)
      ? tabs.map((tab: Partial<LibraryTab> | null) => ({
          title: String(tab?.title ?? ""),
          library_ids: (tab?.library_ids ?? []).filter(Number.isInteger),
        }))
      : [];
  } catch {
    return [];
  }
}

/** The setting's stored form. No tabs stores as empty, which leaves them to each app. */
export function joinLibraryTabs(tabs: LibraryTab[]): string {
  return tabs.length === 0 ? "" : JSON.stringify(tabs);
}

export function moveTab(tabs: LibraryTab[], from: number, by: number): LibraryTab[] {
  const to = from + by;
  const moved = tabs[from];
  if (!moved || to < 0 || to >= tabs.length) return tabs;
  const next = tabs.filter((_, index) => index !== from);
  next.splice(to, 0, moved);
  return next;
}

/** The libraries `index` may hold: its own and those in no other tab. */
export function librariesFor(tabs: LibraryTab[], index: number, all: number[]): number[] {
  const taken = new Set(tabs.flatMap((tab, i) => (i === index ? [] : tab.library_ids)));
  return all.filter((id) => !taken.has(id));
}
