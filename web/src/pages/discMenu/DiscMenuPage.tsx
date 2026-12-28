import { useCallback, useEffect, useRef, useState } from "react";
import { useLocation, useNavigate, useParams } from "react-router";
import { ArrowLeft } from "lucide-react";
import { useT } from "@/i18n";
import { usePlayerConfig } from "@/player/context/PlayerConfigContext";
import { playerFetchResponse } from "@/player/player-fetch";
import { playerV2, playerV2Origin, type PlayerV2Body } from "@/player/player-v2";
import { PlaybackConfigProvider } from "@/playback/PlaybackConfigProvider";
import { useWatchPlaybackController } from "@/playback/watchPlaybackContext";
import {
  discMenuHref,
  discSubtitleChoice,
  nextButton,
  readDiscSession,
  writeDiscSession,
  type Direction,
  type DiscMenu,
} from "./discMenuSession";

type Step = Omit<PlayerV2Body<"POST /api/v2/playback/disc-menu">, "file_id" | "state">;

const ARROWS: Record<string, Direction> = {
  ArrowUp: "up",
  ArrowDown: "down",
  ArrowLeft: "left",
  ArrowRight: "right",
};
const PRESS_KEYS = new Set(["Enter", " "]);
const EXIT_KEYS = new Set(["Escape", "Backspace", "BrowserBack", "GoBack"]);
/** A clip of a single picture that loops is not asked for again and again. */
const MIN_CLIP_MS = 1000;
const PRESSED_LOOK_MS = 150;

/**
 * The menus of a DVD image, as a DVD player shows them. The server runs the
 * disc; this page plays the clip it names, draws the disc's own highlights over
 * it and sends back what the viewer presses. The disc's titles play in the
 * ordinary player, which returns here.
 */
export default function DiscMenuPage() {
  const { fileId = "" } = useParams<{ fileId: string }>();
  // Another disc is another player.
  return (
    <PlaybackConfigProvider>
      <Disc key={fileId} fileId={fileId} />
    </PlaybackConfigProvider>
  );
}

function Disc({ fileId }: { fileId: string }) {
  const t = useT();
  const config = usePlayerConfig();
  const navigate = useNavigate();
  const location = useLocation();
  const { startPlayback } = useWatchPlaybackController();
  const video = useRef<HTMLVideoElement>(null);
  const clips = useRef(new Map<string, string>());
  const busy = useRef(false);
  const holdTimer = useRef<number | undefined>(undefined);
  const clipStarted = useRef(0);
  const alive = useRef(true);

  const [menu, setMenu] = useState<DiscMenu | null>(null);
  const [source, setSource] = useState<{ id: string; url: string } | null>(null);
  const [selected, setSelected] = useState(0);
  const [pressed, setPressed] = useState(false);
  const [buttonsShown, setButtonsShown] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const [returnHref] = useState(
    () =>
      (location.state as { returnHref?: string } | null)?.returnHref ??
      readDiscSession(fileId)?.returnHref ??
      "/",
  );

  const leave = useCallback(() => {
    writeDiscSession(fileId, null);
    navigate(returnHref, { replace: true });
  }, [fileId, navigate, returnHref]);

  const loadClip = useCallback(
    async (id: string) => {
      const known = clips.current.get(id);
      if (known) return known;
      const response = await playerFetchResponse(
        config,
        `${playerV2Origin(config)}/api/v2/playback/disc-menu/${encodeURIComponent(fileId)}/clips/${id}`,
      );
      if (!response.ok) throw new Error(t("web.player.error.requestFailed"));
      const url = URL.createObjectURL(await response.blob());
      if (!alive.current) {
        URL.revokeObjectURL(url);
        return url;
      }
      clips.current.set(id, url);
      return url;
    },
    [config, fileId, t],
  );

  const step = useCallback(
    async (action: Step, state?: string) => {
      if (busy.current) return;
      busy.current = true;
      window.clearTimeout(holdTimer.current);
      try {
        const next = await playerV2(config, "POST /api/v2/playback/disc-menu", {
          body: { ...action, file_id: fileId, state },
        });
        if (!alive.current) return;
        if (next.title) {
          const { title } = next;
          writeDiscSession(fileId, { state: next.state, returnHref });
          startPlayback(
            {
              contentId: title.content_id,
              fileId: Number(title.file_id),
              versionPicked: true,
              restart: title.start_seconds === 0 && !title.resume,
              startSeconds: title.start_seconds > 0 ? title.start_seconds : undefined,
              audioTrackIndex: title.audio_track_index,
              ...discSubtitleChoice(title.subtitle_track_index),
              returnHref: discMenuHref(fileId),
            },
            "viewer",
          );
          return;
        }
        if (!next.clip) {
          leave();
          return;
        }
        const url = await loadClip(next.clip.id);
        if (!alive.current) return;
        const element = video.current;
        clipStarted.current = performance.now();
        setMenu(next);
        setSelected(next.clip.selected);
        setPressed(false);
        setButtonsShown(next.clip.buttons_from <= 0);
        setSource({ id: next.clip.id, url });
        if (element && element.src === url) {
          element.currentTime = 0;
          void element.play().catch(() => undefined);
        }
      } catch (cause) {
        if (alive.current) {
          setPressed(false);
          setError(cause instanceof Error ? cause.message : t("web.player.error.requestFailed"));
        }
      } finally {
        busy.current = false;
      }
    },
    [config, fileId, leave, loadClip, returnHref, startPlayback, t],
  );

  // Opened from the movie's page, the disc starts over.
  const inserted = useRef(Boolean((location.state as { returnHref?: string } | null)?.returnHref));

  const begin = useCallback(() => {
    setError(null);
    if (inserted.current) writeDiscSession(fileId, null);
    inserted.current = false;
    const session = readDiscSession(fileId);
    if (!session) void step({ action: "start" });
    else void step({ action: session.ended ? "finished" : "menu" }, session.state);
  }, [fileId, step]);

  const beginOnce = useRef(begin);
  useEffect(() => {
    const urls = clips.current;
    alive.current = true;
    beginOnce.current();
    return () => {
      alive.current = false;
      window.clearTimeout(holdTimer.current);
      for (const url of urls.values()) URL.revokeObjectURL(url);
      urls.clear();
    };
  }, []);

  // Browsers may refuse sound before the viewer has touched the page.
  useEffect(() => {
    const element = video.current;
    if (!element || !source) return;
    void element.play().catch(() => {
      element.muted = true;
      void element.play().catch(() => undefined);
    });
  }, [source]);

  const clip = menu?.clip;

  const press = useCallback(
    (button: number) => {
      if (!menu?.clip || !buttonsShown || busy.current || button < 1) return;
      setSelected(button);
      setPressed(true);
      window.setTimeout(() => void step({ action: "press", button }, menu.state), PRESSED_LOOK_MS);
    },
    [buttonsShown, menu, step],
  );

  const select = useCallback(
    (button: number) => {
      if (pressed) return;
      setSelected(button);
      if (menu?.clip?.buttons[button - 1]?.auto) press(button);
    },
    [menu, press, pressed],
  );

  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if (event.altKey || event.ctrlKey || event.metaKey) return;
      const direction = ARROWS[event.key];
      if (EXIT_KEYS.has(event.key)) leave();
      else if (!clip) return;
      else if (direction && buttonsShown) {
        const next = nextButton(clip, selected, direction);
        if (next !== selected) select(next);
      } else if (PRESS_KEYS.has(event.key)) {
        if (event.repeat) return;
        // Without buttons OK skips on, past a logo or a warning.
        if (clip.buttons.length > 0) press(selected);
        else void step({ action: "finished" }, menu?.state);
      } else if (!direction) return;
      event.preventDefault();
      event.stopPropagation();
    };
    window.addEventListener("keydown", onKey, true);
    return () => window.removeEventListener("keydown", onKey, true);
  }, [buttonsShown, clip, leave, menu, press, select, selected, step]);

  const onEnded = () => {
    if (!clip || !menu) return;
    setButtonsShown(true);
    if (clip.hold_seconds < 0) return;
    const wait = Math.max(
      clip.hold_seconds * 1000,
      MIN_CLIP_MS - (performance.now() - clipStarted.current),
      0,
    );
    holdTimer.current = window.setTimeout(
      () => void step({ action: "finished", button: selected || undefined }, menu.state),
      wait,
    );
  };

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black text-white">
      {clip && source ? (
        <div
          className="relative max-h-full max-w-full"
          style={{
            aspectRatio: clip.aspect_ratio,
            width: `min(100vw, calc(100vh * ${clip.aspect_ratio}))`,
          }}
          data-testid="disc-menu"
        >
          <video
            ref={video}
            src={source.url}
            className="h-full w-full object-fill"
            playsInline
            onTimeUpdate={(event) => {
              if (event.currentTarget.currentTime >= clip.buttons_from) setButtonsShown(true);
            }}
            onEnded={onEnded}
          />
          {buttonsShown &&
            clip.buttons.map((button, index) => {
              const number = index + 1;
              const lit = number === selected;
              return (
                <button
                  key={number}
                  type="button"
                  tabIndex={-1}
                  aria-label={String(number)}
                  aria-pressed={lit}
                  className="absolute cursor-pointer bg-[length:100%_100%] outline-none"
                  style={{
                    left: `${(button.x / clip.width) * 100}%`,
                    top: `${(button.y / clip.height) * 100}%`,
                    width: `${(button.width / clip.width) * 100}%`,
                    height: `${(button.height / clip.height) * 100}%`,
                    backgroundImage: lit
                      ? `url(${pressed ? button.pressed_image : button.selected_image})`
                      : undefined,
                  }}
                  onPointerMove={() => {
                    if (!lit && !button.auto) select(number);
                  }}
                  onClick={() => press(number)}
                />
              );
            })}
        </div>
      ) : (
        !error && <p role="status">{t("common.loading")}</p>
      )}
      {error && (
        <div
          role="alert"
          className="absolute flex max-w-md flex-col items-center gap-4 rounded-lg bg-black/80 p-6 text-center"
        >
          <p>{error}</p>
          <button type="button" className="underline" onClick={begin}>
            {t("common.retry")}
          </button>
        </div>
      )}
      <button
        type="button"
        aria-label={t("common.back")}
        className="absolute start-4 top-4 rounded-full bg-black/40 p-2 opacity-40 transition-opacity hover:opacity-100 focus-visible:opacity-100"
        onClick={leave}
      >
        <ArrowLeft className="size-6" />
      </button>
    </div>
  );
}
