// SPDX-License-Identifier: GPL-3.0-or-later

#include "model.h"

#include <cstdio>
#include <cstring>

#include "log.h"
#include "path.h"

namespace idroid::model {
namespace {

constexpr CacheWord kIPhone14Compositor[] = {
    {0x184301BB4, 0x140DBE09, 0xD503237F},  // AccelServer::renderer: b sw_renderer / pacibsp
    {0x1846BA540, 0xD2800000, 0xD503237F},  // CAMetalContextCreate: mov x0, #0 / pacibsp
    {0x1846BA544, 0xD65F03C0, 0xA9BE4FF4},  //   ret / stp x20, x19, [sp, #-0x20]!
};

// Their PACIBSPPC prologues are NOPs in a prepared cache (fwprep's plainX1).
constexpr CacheWord kDuoCompositor[] = {
    {0x18428D57C, 0x140D9994, 0xD503201F},  // AccelServer::renderer: b sw_renderer / nop
    {0x18463BC0C, 0xD2800000, 0xD503201F},  // CAMetalContextCreate: mov x0, #0 / nop
    {0x18463BC10, 0xD65F03C0, 0xA9BE4FF4},  //   ret / stp x20, x19, [sp, #-0x20]!
};

constexpr Model kModels[] = {
    {"iPhone14,7", "D27AP", "D27", "24B156",
     "Darwin Kernel Version 27.2.0: Tue Oct 13 21:26:30 PDT 2026; "
     "root:xnu-13432.42.3~28/RELEASE_ARM64_T8110",
     {{"disp0", 0, 1170, 2532, 460, 1170, 2532, 3}, {}},
     1, kIPhone14Compositor, sizeof kIPhone14Compositor / sizeof kIPhone14Compositor[0], 2, 0},
    // The Duo renders its inner display at 2007 x 2853 for an 1878 x 2670 panel.
    {"iPhone19,4", "V68AP", "V68", "24B91034",
     "Darwin Kernel Version 27.2.0: Tue Oct 13 21:26:30 PDT 2026; "
     "root:xnu-13432.42.3~28/RELEASE_ARM64_T8160",
     {{"disp0", 0, 1398, 2034, 460, 1398, 2034, 3},
      {"dispsec", 1, 1878, 2670, 430, 2007, 2853, 3}},
     2, kDuoCompositor, sizeof kDuoCompositor / sizeof kDuoCompositor[0], 12, 0x199E64238},
};

const Model* g_current = &kModels[0];
Canvas g_canvas_overrides[2];  // by display index; zero: the phone's own canvas

}  // namespace

const Model* by_device(const char* device) {
  if (!device) return nullptr;
  for (const Model& m : kModels)
    if (strcmp(m.device, device) == 0) return &m;
  return nullptr;
}

const Panel* panel_for(const Model& model, const char* pipe) {
  if (!pipe) return nullptr;
  for (size_t i = 0; i < model.panel_count; ++i)
    if (strcmp(model.panels[i].pipe, pipe) == 0) return &model.panels[i];
  return nullptr;
}

bool override_canvas(const char* pipe, uint32_t width, uint32_t height) {
  int index = pipe && strcmp(pipe, "disp0") == 0 ? 0 : pipe && strcmp(pipe, "dispsec") == 0 ? 1 : -1;
  // Every panel here is @3x. A canvas in whole points keeps UIKit's bounds integral.
  if (index < 0 || width < 300 || height < 300 || width > 8192 || height > 8192 ||
      width % 3 != 0 || height % 3 != 0)
    return false;
  g_canvas_overrides[index] = {width, height};
  return true;
}

bool canvas_overridden(const Panel& panel) {
  return panel.index < 2 && g_canvas_overrides[panel.index].width != 0;
}

Canvas canvas(const Panel& panel) {
  if (canvas_overridden(panel)) return g_canvas_overrides[panel.index];
  return {panel.canvas_width, panel.canvas_height};
}

Canvas physical(const Panel& panel) {
  if (canvas_overridden(panel)) return canvas(panel);
  return {panel.width, panel.height};
}

void load() {
  char hp[path::kMax];
  if (path::resolve("/System/Library/Caches/idroid/model", true, hp) != 0) return;
  FILE* f = fopen(hp, "r");
  if (!f) return;  // a root prepared before the stamp: the first phone
  char line[64] = {};
  bool read = fgets(line, sizeof line, f) != nullptr;
  fclose(f);
  if (!read) return;
  line[strcspn(line, " \t\r\n")] = 0;
  if (const Model* m = by_device(line)) {
    g_current = m;
  } else if (line[0]) {
    logf("ikernel: unknown model %s: answering as %s", line, g_current->device);
  }
}

const Model& current() { return *g_current; }

}  // namespace idroid::model
