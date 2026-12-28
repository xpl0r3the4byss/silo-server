import { Disc3 } from "lucide-react";
import type { CatalogDisc } from "@/api/types";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { CHOOSE_DISC_LABEL, discDetail, discTitle } from "./discSet";

/** The discs of a set, as in its box. The set can be a movie's or a season's. */
export default function ChooseDiscDialog({
  discs,
  open,
  onOpenChange,
  onChoose,
}: {
  discs: CatalogDisc[];
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onChoose: (disc: CatalogDisc) => void;
}) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent aria-describedby={undefined}>
        <DialogHeader>
          <DialogTitle>{CHOOSE_DISC_LABEL}</DialogTitle>
        </DialogHeader>
        <div className="flex flex-col gap-2">
          {discs.map((disc) => (
            <Button
              key={disc.file_id}
              variant="outline"
              className="h-auto justify-start gap-3 py-3 text-start whitespace-normal"
              onClick={() => onChoose(disc)}
            >
              <Disc3 className="size-6" />
              <span className="flex flex-col">
                <span className="font-semibold">{discTitle(disc)}</span>
                <span className="text-muted-foreground text-sm">{discDetail(disc)}</span>
              </span>
            </Button>
          ))}
        </div>
      </DialogContent>
    </Dialog>
  );
}
