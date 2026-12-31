function out = crimson_store (action, item)
  % Keeps plots and metrics until the program or cell ends; survives clear all.
  persistent views metrics
  mlock ();
  if (! iscell (views))
    views = {};
    metrics = {};
  endif
  out = [];
  switch (action)
    case "view"
      views{end+1} = item;
    case "views"
      out = views;
    case "setviews"
      views = item;
    case "metric"
      metrics{end+1} = item;
    case "take"
      out = struct ("views", {views}, "metrics", {metrics});
      views = {};
      metrics = {};
  endswitch
endfunction
