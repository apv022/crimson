function crimson_done (scratch, number)
  reply = struct ("error", fileread (fullfile (scratch, "cells", "state")), "variables", {{}}, "views", {{}});
  try
    reply.variables = crimson_vars ();
    got = crimson_store ("take");
    views = got.views;
    if (! isempty (got.metrics))
      rows = cellfun (@(m) {m.name, m.metric.value, crimson_unit(m.metric)}, got.metrics, "uniformoutput", false);
      cols = cellfun (@(n) struct ("name", n), {"name", "value", "unit"}, "uniformoutput", false);
      views{end+1} = struct ("type", "table", "title", "Metrics", "table", struct ("columns", {cols}, "rows", {rows}));
    endif
    reply.views = [views, crimson_figures(fullfile (scratch, "figures"))];
  catch err
    printf ("a figure could not be shown: %s\n", err.message);
  end_try_catch
  fid = fopen (fullfile (scratch, "cells", sprintf ("%d.json", number)), "w");
  fputs (fid, jsonencode (reply));
  fclose (fid);
  fflush (stderr);
  % Octave would read "\x1ec" as one character, hence the octal escape.
  printf ("\036crimson-done %d\n", number);
  fflush (stdout);
endfunction

function u = crimson_unit (m)
  u = "";
  if (isfield (m, "text"))
    u = m.text;
  elseif (isfield (m, "unit"))
    u = m.unit;
  endif
endfunction
