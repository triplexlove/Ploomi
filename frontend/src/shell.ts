/* 页面骨架：主窗口和快捷面板各是一个 Wails 窗口，装同一份前端，靠 ?screen= 区分。 */

export const MAIN_SHELL = `
<section class="window" id="window" aria-label="Ploomi 主窗口">
  <aside class="sidebar" id="sidebar" aria-label="侧边栏"></aside>
  <div class="content">
    <header class="toolbar" id="toolbar">
      <button type="button" class="back" id="backBtn" data-filter="all" aria-label="返回所有服务" title="返回所有服务（Esc）" hidden><svg class="icon" aria-hidden="true"><use href="#i-chev"/></svg>所有服务</button>
      <div class="view-head">
        <h1 class="view-title" id="viewTitle">所有服务</h1>
        <div class="view-sub" id="viewSub"></div>
      </div>
      <div class="search">
        <svg class="icon" aria-hidden="true"><use href="#i-search"/></svg>
        <input id="search" type="search" autocomplete="off" spellcheck="false" aria-label="搜索项目、服务或端口" placeholder="搜索项目、服务或端口">
        <kbd>⌘F</kbd>
        <button type="button" class="search-clear" data-clear-search aria-label="清除搜索" title="清除搜索" hidden><svg class="icon" aria-hidden="true"><use href="#i-close"/></svg></button>
      </div>
      <div class="seg" role="group" aria-label="分组方式" id="groupBy">
        <button type="button" data-group="project" aria-pressed="true">按项目</button>
        <button type="button" data-group="runtime" aria-pressed="false">按运行时</button>
      </div>
      <button type="button" class="icon-btn" id="refresh" aria-label="重新扫描" title="重新扫描"><svg class="icon" aria-hidden="true"><use href="#i-refresh"/></svg></button>
    </header>
    <main class="main" id="main"></main>
  </div>
</section>`;

export const PANEL_SHELL = `<section class="panel" id="panel" aria-label="Ploomi 快捷面板"></section>`;
