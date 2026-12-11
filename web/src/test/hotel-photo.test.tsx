import { cleanup, fireEvent, render } from "@testing-library/react";
import { afterEach, describe, expect, test } from "vitest";

import { HotelPhoto } from "@/components/roomlock/hotel-photo";
import type { Photo } from "@/fixtures/types";

afterEach(cleanup);

const photo = (key: string): Photo => ({
  url: `/photos/${key}-1280.webp`,
  smallUrl: `/photos/${key}-640.webp`,
});

describe("HotelPhoto", () => {
  test("020 R10: HotelPhoto renders the image or the placeholder", () => {
    // With a photo: one decorative <img> with both widths, filling the slot.
    const { container, rerender } = render(
      <HotelPhoto
        photo={photo("hotel-07")}
        sizes="(min-width: 640px) 224px, calc(100vw - 32px)"
        className="aspect-[16/9]"
      />
    );
    const slot = container.querySelector("[data-slot=hotel-photo]")!;
    expect(slot.className).toContain("relative");
    expect(slot.className).toContain("overflow-hidden");
    expect(slot.className).toContain("aspect-[16/9]");
    const img = slot.querySelector("img")!;
    expect(img.getAttribute("src")).toBe("/photos/hotel-07-1280.webp");
    expect(img.getAttribute("srcset")).toBe(
      "/photos/hotel-07-640.webp 640w, /photos/hotel-07-1280.webp 1280w"
    );
    expect(img.getAttribute("sizes")).toBe(
      "(min-width: 640px) 224px, calc(100vw - 32px)"
    );
    expect(img.getAttribute("alt")).toBe("");
    expect(img.getAttribute("width")).toBe("1280");
    expect(img.getAttribute("height")).toBe("720");
    expect(img.getAttribute("loading")).toBe("lazy");
    expect(img.className).toContain("object-cover");
    expect(slot.querySelector("svg")).toBeNull();

    // The hero loads eagerly, first (R12).
    rerender(<HotelPhoto photo={photo("hotel-07")} priority />);
    const hero = container.querySelector("img")!;
    expect(hero.getAttribute("loading")).toBe("eager");
    expect(hero.getAttribute("fetchpriority")).toBe("high");

    // Without a photo: 005's placeholder, no <img>.
    rerender(<HotelPhoto photo={null} />);
    expect(container.querySelector("img")).toBeNull();
    expect(container.querySelector("svg[aria-hidden=true]")).not.toBeNull();
  });

  test("020 R13: a failed load shows the placeholder, and a new photo is tried again", () => {
    const { container, rerender } = render(
      <HotelPhoto photo={photo("missing")} />
    );
    fireEvent.error(container.querySelector("img")!);
    expect(container.querySelector("img")).toBeNull();
    expect(container.querySelector("svg")).not.toBeNull();
    // The same slot with another photo is not stuck on the placeholder.
    rerender(<HotelPhoto photo={photo("hotel-01")} />);
    expect(container.querySelector("img")?.getAttribute("src")).toBe(
      "/photos/hotel-01-1280.webp"
    );
  });
});
