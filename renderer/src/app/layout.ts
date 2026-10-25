import { Actions, DockLocation, Model, TabNode, type IJsonModel } from "flexlayout-react";
import { TOOLS } from "./tools";

export const DEFAULT_LAYOUT: IJsonModel = {
  global: {
    tabEnableClose: false,
  tabSetEnableMaximize: false,
    tabSetEnableDrop: true,
    splitterSize: 5,
    splitterExtra: 4,
  },
  borders: [],
  layout: {
    type: "row",
    children: [
      {
        type: "tabset", id: "project-tabs", weight: 16,
        children: [{ type: "tab", id: "project-panel", name: "Project", component: "project" }],
      },
      {
        type: "column", weight: 84,
        children: [
          {
            type: "row", weight: 76,
            children: [
              {
                type: "tabset", id: "workspace-tabs", weight: 78, selected: TOOLS.findIndex(tool => tool.id === "physics"),
                children: TOOLS.map(tool => ({
                  type: "tab", id: `tool-${tool.id}`, name: tool.label,
                  component: tool.id, enableClose: false,
                })),
              },
              {
                type: "tabset", id: "inspector-tabs", weight: 22,
                children: [{ type: "tab", id: "inspector-panel", name: "Inspector", component: "inspector" }],
              },
            ],
          },
          {
            type: "tabset", id: "bottom-tabs", weight: 24, selected: 0,
            children: [
              { type: "tab", id: "console-panel", name: "Console", component: "console" },
              { type: "tab", id: "terminal-panel", name: "Terminal", component: "terminal" },
              { type: "tab", id: "timeline-panel", name: "Timeline", component: "timeline" },
            ],
          },
        ],
      },
    ],
  },
};


export function loadLayout(): Model {
  try {
    const saved = localStorage.getItem("crimson.layout.v2");
    if (saved) {
      const model = Model.fromJson(JSON.parse(saved));
      let migrated = false;
      const retiredTabs: string[] = [];
      model.visitNodes(node => {
        if (node.getType() !== "tab") return;
        const tab = node as TabNode;
        const component = tab.getComponent();
        if (component === "experiment" || component === "plot" || component === "plots" || component === "signal-viewer"
          || tab.getId() === "tool-plots" || tab.getId() === "tool-plot") retiredTabs.push(tab.getId());
      });
      for (const id of retiredTabs) {
        if (model.getNodeById(id)) model.doAction(Actions.deleteTab(id));
        migrated = true;
      }

      const workspace = model.getNodeById("workspace-tabs");
      if (workspace) {
        for (const tool of TOOLS) {
          const id = `tool-${tool.id}`;
          if (model.getNodeById(id)) continue;
          model.doAction(Actions.addNode({
            type: "tab", id, name: tool.label, component: tool.id, enableClose: false,
          }, workspace.getId(), DockLocation.CENTER, workspace.getChildren().length, false));
          migrated = true;
        }
      }
      if (!model.getNodeById("terminal-panel") && model.getNodeById("bottom-tabs")) {
        model.doAction(Actions.addNode({
          type: "tab", id: "terminal-panel", name: "Terminal", component: "terminal",
        }, "bottom-tabs", DockLocation.CENTER, 1, false));
        migrated = true;
      }
      if (migrated) localStorage.setItem("crimson.layout.v2", JSON.stringify(model.toJson()));
      return model;
    }
  } catch { localStorage.removeItem("crimson.layout.v2"); }
  return Model.fromJson(DEFAULT_LAYOUT);
}
