function vars = crimson_vars ()
  % Summaries of the variables in the base workspace.
  vars = {};
  % Going through a variable keeps the user's ans as it was.
  evalin ("base", "crimson_tmp_ = whos;");
  w = evalin ("base", "crimson_tmp_");
  evalin ("base", "clear crimson_tmp_");
  for i = 1:min (numel (w), 300)
    name = w(i).name;
    if (strncmp (name, "crimson_", 8) || strncmp (name, "__", 2))
      continue
    endif
    text = "";
    try
      if (prod (w(i).size) <= 200)
        v = evalin ("base", name);
        if (isnumeric (v) || islogical (v))
          text = mat2str (v, 6);
        elseif (ischar (v))
          text = ["\"" v(:).' "\""];
        else
          text = strtrim (regexprep (disp (v), '\s+', " "));
        endif
      endif
    catch
    end_try_catch
    if (numel (text) > 160)
      text = [text(1:157) "..."];
    endif
    vars{end+1} = struct ("name", name, "type", w(i).class, "shape", strjoin (arrayfun (@num2str, w(i).size, "uniformoutput", false), "x"), "summary", text);
  endfor
endfunction
