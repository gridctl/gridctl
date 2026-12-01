// Stored pane sizes are pixels measured at a 16 px root. Emit them as rem so
// they compose with the interface scale on <html> instead of ignoring it.
// Integer pixels divided by 16 are exact; do not round.

export function pxToRem(px: number): string {
  return `${px / 16}rem`;
}

export function zoomSizeToRem(size: number): string {
  return pxToRem(size);
}
