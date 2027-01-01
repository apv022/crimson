function crimson_plot (x, y, label, unit, xlabel, xunit, title)
  % crimson_plot (X, Y [, LABEL [, UNIT [, XLABEL [, XUNIT [, TITLE]]]]])
  % Add a curve to a Crimson chart. Curves with the same title share a chart.
  if (nargin < 3), label = "y"; endif
  if (nargin < 4), unit = ""; endif
  if (nargin < 5), xlabel = "x"; endif
  if (nargin < 6), xunit = ""; endif
  if (nargin < 7), title = "Plot"; endif
  if (numel (x) != numel (y) || isempty (x))
    error ("crimson_plot: x has %d points but y has %d", numel (x), numel (y));
  endif
  s = struct ("name", label, "x", {crimson_list(x)}, "y", {crimson_list(y)});
  views = crimson_store ("views");
  for i = 1:numel (views)
    if (strcmp (views{i}.type, "plot") && strcmp (views{i}.title, title))
      views{i}.plot.series{end+1} = s;
      crimson_store ("setviews", views);
      return
    endif
  endfor
  p = struct ("x", struct ("label", xlabel, "unit", xunit), "y", struct ("label", label, "unit", unit), "series", {{s}});
  crimson_store ("view", struct ("type", "plot", "title", title, "plot", p));
endfunction
