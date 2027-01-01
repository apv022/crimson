function crimson_cell (scratch, number)
  % Runs one cell in the base workspace; crimson_done reports how it went,
  % also after an interrupt.
  state = fullfile (scratch, "cells", "state");
  save_text (state, "interrupted");
  try
    code = fileread (fullfile (scratch, "cells", sprintf ("%d.m", number)));
    evalin ("base", code);
    save_text (state, "");
  catch err
    text = err.message;
    for s = err.stack(:).'
      if (isempty (strfind (s.name, "crimson_")) && s.line > 0)
        text = sprintf ("%s\n    in %s at line %d", text, s.name, s.line);
      endif
    endfor
    save_text (state, text);
  end_try_catch
endfunction

function save_text (path, text)
  fid = fopen (path, "w");
  fputs (fid, text);
  fclose (fid);
endfunction
