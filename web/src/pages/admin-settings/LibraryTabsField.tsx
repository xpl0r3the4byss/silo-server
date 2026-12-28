import { ArrowDown, ArrowUp, Plus, Trash2 } from "lucide-react";

import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { SearchableMultiSelect } from "@/components/ui/searchable-select";
import { useAdminLibraries } from "@/hooks/queries/admin/libraries";

import {
  joinLibraryTabs,
  LIBRARY_TABS_TEXT as TEXT,
  librariesFor,
  moveTab,
  parseLibraryTabs,
} from "./libraryTabs";

export interface LibraryTabsFieldProps {
  /** `ui.library_tabs`: a JSON list of tabs, or empty. */
  value: string;
  onChange: (value: string) => void;
  disabled?: boolean;
}

/** The Apple TV app's library tabs: a name, its libraries, and the order. */
export function LibraryTabsField({ value, onChange, disabled }: LibraryTabsFieldProps) {
  const { data: libraries = [] } = useAdminLibraries();
  const names = new Map(libraries.map((library) => [String(library.id), library.name]));
  const tabs = parseLibraryTabs(value);
  const stage = (next: typeof tabs) => onChange(joinLibraryTabs(next));
  const change = (index: number, patch: Partial<(typeof tabs)[number]>) =>
    stage(tabs.map((tab, i) => (i === index ? { ...tab, ...patch } : tab)));

  return (
    <div className="space-y-3 py-3.5">
      <p className="text-muted-foreground text-sm">{TEXT.about}</p>
      {tabs.map((tab, index) => {
        const name = tab.title || TEXT.unnamed(index);
        return (
          <div key={index} className="flex flex-col gap-2 sm:flex-row sm:items-center">
            <Input
              className="sm:w-48"
              aria-label={TEXT.nameOf(index)}
              placeholder={TEXT.name}
              maxLength={40}
              value={tab.title}
              disabled={disabled}
              onChange={(event) => change(index, { title: event.target.value })}
            />
            <div className="min-w-0 flex-1">
              <SearchableMultiSelect
                options={librariesFor(
                  tabs,
                  index,
                  libraries.map((library) => library.id),
                ).map(String)}
                value={tab.library_ids.map(String)}
                onChange={(ids) => change(index, { library_ids: ids.map(Number) })}
                getLabel={(id) => names.get(id) ?? TEXT.library(id)}
                placeholder={TEXT.choose}
                disabled={disabled}
              />
            </div>
            <div className="flex shrink-0 gap-1">
              <Button
                type="button"
                variant="ghost"
                size="icon"
                aria-label={TEXT.moveLeft(name)}
                disabled={disabled || index === 0}
                onClick={() => stage(moveTab(tabs, index, -1))}
              >
                <ArrowUp aria-hidden="true" />
              </Button>
              <Button
                type="button"
                variant="ghost"
                size="icon"
                aria-label={TEXT.moveRight(name)}
                disabled={disabled || index === tabs.length - 1}
                onClick={() => stage(moveTab(tabs, index, 1))}
              >
                <ArrowDown aria-hidden="true" />
              </Button>
              <Button
                type="button"
                variant="ghost"
                size="icon"
                aria-label={TEXT.remove(name)}
                disabled={disabled}
                onClick={() => stage(tabs.filter((_, i) => i !== index))}
              >
                <Trash2 aria-hidden="true" />
              </Button>
            </div>
          </div>
        );
      })}
      <Button
        type="button"
        variant="outline"
        size="sm"
        disabled={disabled}
        onClick={() => stage([...tabs, { title: "", library_ids: [] }])}
      >
        <Plus aria-hidden="true" />
        {TEXT.add}
      </Button>
    </div>
  );
}
