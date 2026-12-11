// SPDX-License-Identifier: GPL-3.0-or-later

// Host test of the model table and host-shaped canvases (kernel/model.cpp).
#include <cstdarg>
#include <cstdio>
#include <cstring>

#include "../../kernel/model.h"
#include "../../kernel/path.h"

namespace idroid {
void logf(const char*, ...) {}
namespace path {
int resolve(const char*, bool, char*, char*, const char*) { return 1; }
}  // namespace path
}  // namespace idroid

using namespace idroid;

int main() {
  int failures = 0;
  auto check = [&](bool ok, const char* what) {
    if (!ok) printf("modeltest: %s\n", what);
    failures += !ok;
  };

  const model::Model* phone = model::by_device("iPhone14,7");
  const model::Model* duo = model::by_device("iPhone19,4");
  check(phone && phone->panel_count == 1 && !strcmp(phone->board, "D27AP"), "iPhone 14 identity");
  check(duo && duo->panel_count == 2 && !strcmp(duo->board, "V68AP") &&
            !strcmp(duo->build, "24B91034"),
        "Duo identity");
  check(!model::by_device("iPhone1,1") && !model::by_device(nullptr), "unknown models");
  if (!phone || !duo) return 1;

  const model::Panel* outer = model::panel_for(*duo, "disp0");
  const model::Panel* inner = model::panel_for(*duo, "dispsec");
  check(outer && outer->index == 0 && outer->width == 1398 && outer->height == 2034 &&
            outer->ppi == 460,
        "Duo outer panel");
  check(inner && inner->index == 1 && inner->width == 1878 && inner->height == 2670 &&
            inner->ppi == 430 && inner->canvas_width == 2007 && inner->canvas_height == 2853,
        "Duo inner panel");
  check(!model::panel_for(*phone, "dispsec"), "one-panel phone");
  if (!outer || !inner) return 1;

  check(!model::canvas_overridden(*inner), "stock canvas first");
  check(!model::override_canvas("dispsec", 2155, 2853), "fractional points refused");
  check(!model::override_canvas("dispext0", 2154, 2853), "unknown pipe refused");
  check(!model::override_canvas("dispsec", 0, 2853), "empty canvas refused");

  // A Galaxy Z Fold 8's screens, keeping the Duo's point widths: iOS gets
  // 466 x 681 points outside and 669 x 886 inside, with no bars or distortion.
  check(model::physical(*inner).width == 1878, "the stock panel as reported");
  check(model::override_canvas("disp0", 1398, 2043), "Fold 8 outer canvas");
  check(model::override_canvas("dispsec", 2007, 2658), "Fold 8 inner canvas");
  model::Canvas c = model::canvas(*outer);
  check(c.width == 1398 && c.height == 2043, "outer override read back");
  c = model::canvas(*inner);
  check(c.width == 2007 && c.height == 2658 && c.height / inner->scale == 886 &&
            model::physical(*inner).width == c.width &&
            model::physical(*inner).height == c.height,
        "inner override read back, as the panel reported");

  printf(failures ? "modeltest: %d failures\n" : "modeltest: ok\n", failures);
  return failures != 0;
}
