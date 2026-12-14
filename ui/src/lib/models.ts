/** modelLabel names a model choice: "default" is the CLI's own pick. */
export function modelLabel(m: string): string {
  return m === "default" ? "CLI default" : m.charAt(0).toUpperCase() + m.slice(1);
}
