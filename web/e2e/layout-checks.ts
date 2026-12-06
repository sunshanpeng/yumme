import { expect, type Page } from "@playwright/test";

// 响应式防静默裁切检查：在 375/768/1024/1440 四档视口下同时核对
// 1) 页面本身无横向溢出；2) 每个可见 <nav> 容器及其中导航项未被容器内部横向裁切或超出视口。
export async function expectCleanResponsiveLayout(
  page: Page,
  widths: readonly number[] = [375, 768, 1024, 1440],
) {
  for (const width of widths) {
    await page.setViewportSize({ width, height: 900 });
    const issues = await page.evaluate(() => {
      const problems: string[] = [];
      if (document.documentElement.scrollWidth > window.innerWidth + 1) {
        problems.push(
          `页面横向溢出: scrollWidth=${document.documentElement.scrollWidth} > innerWidth=${window.innerWidth}`,
        );
      }
      const isVisible = (el: Element) => {
        const style = window.getComputedStyle(el);
        if (style.display === "none" || style.visibility === "hidden" || style.opacity === "0") return false;
        const rect = el.getBoundingClientRect();
        return rect.width > 0 && rect.height > 0;
      };
      for (const nav of Array.from(document.querySelectorAll("nav"))) {
        if (!isVisible(nav)) continue;
        const navLabel = nav.getAttribute("aria-label") || nav.textContent?.trim().slice(0, 24) || "未命名导航";
        const navRect = nav.getBoundingClientRect();
        if (nav.scrollWidth > nav.clientWidth + 1) {
          problems.push(`导航「${navLabel}」内部发生横向裁切: scrollWidth=${nav.scrollWidth} > clientWidth=${nav.clientWidth}`);
        }
        for (const child of Array.from(nav.children)) {
          if (!isVisible(child)) continue;
          if (child.scrollWidth > child.clientWidth + 1) {
            problems.push(`导航「${navLabel}」子容器内部横向裁切: scrollWidth=${child.scrollWidth} > clientWidth=${child.clientWidth}`);
          }
        }
        for (const item of Array.from(nav.querySelectorAll("a, button"))) {
          if (!isVisible(item)) continue;
          const itemRect = item.getBoundingClientRect();
          const itemLabel = item.textContent?.trim() || item.getAttribute("aria-label") || "未命名链接";
          if (itemRect.left < -1 || itemRect.right > window.innerWidth + 1) {
            problems.push(`导航项「${itemLabel}」(${navLabel}) 超出视口: left=${Math.round(itemRect.left)}, right=${Math.round(itemRect.right)}, innerWidth=${window.innerWidth}`);
          }
          if (itemRect.left < navRect.left - 1 || itemRect.right > navRect.right + 1) {
            problems.push(`导航项「${itemLabel}」(${navLabel}) 超出导航容器边界: item=[${Math.round(itemRect.left)},${Math.round(itemRect.right)}], nav=[${Math.round(navRect.left)},${Math.round(navRect.right)}]`);
          }
        }
      }
      return problems;
    });
    expect(issues, `${width}px (${page.url()}) 存在布局溢出或导航裁切: ${issues.join("; ")}`).toEqual([]);
  }
  await page.setViewportSize({ width: 1280, height: 900 });
}
