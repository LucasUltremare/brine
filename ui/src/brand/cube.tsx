import { cubeFaces } from "./color";

export interface CubeProps {
  /** Base face colour as 6-digit hex, e.g. a product colour. */
  color: string;
  /** Rendered width and height in px. */
  size?: number;
  /** Accessible label. Without it the cube is decorative (hidden from screen readers). */
  title?: string;
  className?: string;
}

/** Isometric cube (the saltbe "grain of salt"). Top face lighter, right face darker. */
export function Cube({ color, size = 48, title, className }: CubeProps) {
  const { top, left, right } = cubeFaces(color);
  const a11y = title ? { role: "img", "aria-label": title } : { "aria-hidden": true };
  return (
    <svg viewBox="0 0 100 100" width={size} height={size} className={className} {...a11y}>
      {title ? <title>{title}</title> : null}
      <g strokeLinejoin="round" strokeWidth={1.5} stroke="rgba(5,13,27,0.25)">
        <polygon data-face="top" points="50,7 87,28.5 50,50 13,28.5" fill={top} />
        <polygon data-face="left" points="13,28.5 50,50 50,93 13,71.5" fill={left} />
        <polygon data-face="right" points="87,28.5 87,71.5 50,93 50,50" fill={right} />
      </g>
    </svg>
  );
}
