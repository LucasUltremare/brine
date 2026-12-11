import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { Cube } from "./cube";

describe("<Cube>", () => {
  it("renders three faces using the given colour", () => {
    const html = renderToStaticMarkup(<Cube color="#34d399" size={32} />);
    expect(html.match(/<polygon/g)).toHaveLength(3);
    expect(html).toContain('fill="#34d399"');
    expect(html).toContain('aria-hidden="true"');
  });

  it("is labelled when given a title", () => {
    const html = renderToStaticMarkup(<Cube color="#34d399" title="Saltbe Brine" />);
    expect(html).toContain('role="img"');
    expect(html).toContain("<title>Saltbe Brine</title>");
  });
});
