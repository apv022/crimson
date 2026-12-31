function crimson_run (crimson_script, crimson_out)
  % Runs one script file and writes its metrics, plots and errors as JSON.
  crimson_setup ();
  start = pwd ();
  diagnostics = {};
  code = 0;
  try
    evalin ("base", sprintf ("source (\"%s\");", undo_string_escapes (crimson_script)));
  catch err
    code = 1;
    line = 0;
    for s = err.stack(:).'
      if (strcmp (s.file, crimson_script) || strcmp (s.file, fullfile (start, crimson_script)))
        line = s.line;
        break
      endif
    endfor
    if (line <= 0)
      tok = regexp (err.message, 'near line (\d+)', "tokens", "once");
      if (! isempty (tok))
        line = str2double (tok{1});
      endif
    endif
    printf ("error: %s\n", err.message);
    for s = err.stack(:).'
      if (isempty (strfind (s.name, "crimson_run")))
        printf ("    called from %s at line %d\n", s.name, s.line);
      endif
    endfor
    diagnostics = {struct("severity", "error", "message", err.message, "file", crimson_script, "line", max (0, line))};
  end_try_catch
  cd (start);
  got = crimson_store ("take");
  views = [got.views, crimson_figures(fullfile (start, "figures"))];
  vars = crimson_vars ();
  if (! isempty (vars))
    rows = cellfun (@(v) {v.name, v.type, v.shape, v.summary}, vars, "uniformoutput", false);
    cols = cellfun (@(n) struct ("name", n), {"name", "type", "shape", "value"}, "uniformoutput", false);
    views{end+1} = struct ("type", "table", "title", "Variables", "table", struct ("columns", {cols}, "rows", {rows}));
  endif
  fid = fopen (crimson_out, "w");
  fputs (fid, jsonencode (struct ("metrics", {got.metrics}, "views", {views}, "diagnostics", {diagnostics})));
  fclose (fid);
  exit (code);
endfunction
