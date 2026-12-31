function crimson_setup ()
  % Settings for running without a window or a person at the prompt.
  more off;
  page_screen_output (false);
  page_output_immediately (true);
  crash_dumps_octave_core (false);
  sigterm_dumps_octave_core (false);
  warning ("off", "Octave:graphics-toolkit");
  warning ("off", "Octave:gnuplot-graphics");
  set (0, "defaultfigurevisible", "off");
endfunction
