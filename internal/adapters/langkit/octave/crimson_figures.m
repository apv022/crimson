function views = crimson_figures (folder)
  % Turns open figures into views and closes them. Axes made only of lines
  % become charts; anything else is printed to a PNG file in FOLDER.
  views = {};
  figs = sort (get (0, "children"));
  for i = 1:min (numel (figs), 20)
    f = figs(i);
    if (! strcmp (get (f, "type"), "figure"))
      continue
    endif
    ax = flipud (findobj (f, "type", "axes", "-depth", 1));
    ax = ax(! ismember (get (ax, {"tag"}), {"legend", "colorbar"}));
    parts = {};
    native = ! isempty (ax);
    for a = ax(:).'
      p = axes_plot (a);
      if (isempty (p))
        native = false;
        break
      endif
      t = get (get (a, "title"), "string");
      if (! ischar (t) || isempty (t))
        t = sprintf ("Figure %d", double (f));
        if (numel (ax) > 1)
          t = sprintf ("%s, part %d", t, numel (parts) + 1);
        endif
      endif
      parts{end+1} = struct ("type", "plot", "title", t, "plot", p);
    endfor
    if (native)
      views = [views, parts];
    elseif (! isempty (ax))
      name = sprintf ("figure-%d.png", double (f));
      try
        [st, msg] = mkdir (folder);
        print (f, fullfile (folder, name), "-dpng", "-r110");
        views{end+1} = struct ("type", "image", "title", sprintf ("Figure %d", double (f)), "file", ["figures/" name]);
      catch err
        printf ("figure %d could not be saved: %s\n", double (f), err.message);
      end_try_catch
    endif
    close (f);
  endfor
endfunction

function p = axes_plot (a)
  p = [];
  kids = flipud (get (a, "children"));
  series = {};
  for k = kids(:).'
    if (! strcmp (get (k, "type"), "line") || ! isempty (get (k, "zdata")))
      return
    endif
    name = get (k, "displayname");
    if (isempty (name))
      name = sprintf ("series %d", numel (series) + 1);
    endif
    style = "line";
    if (strcmp (get (k, "linestyle"), "none"))
      style = "points";
    elseif (! strcmp (get (k, "linestyle"), "-"))
      style = "dashed";
    endif
    series{end+1} = struct ("name", name, "x", {crimson_list(get (k, "xdata"))}, "y", {crimson_list(get (k, "ydata"))}, "style", style);
  endfor
  if (isempty (series))
    return
  endif
  xl = get (get (a, "xlabel"), "string");
  yl = get (get (a, "ylabel"), "string");
  p = struct ("x", struct ("label", xl, "log", strcmp (get (a, "xscale"), "log")), "y", struct ("label", yl, "log", strcmp (get (a, "yscale"), "log")), "series", {series});
endfunction
