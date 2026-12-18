# General Text Editor

The General Text Editor opens the selected project file and initializes its
buffer from the contents supplied by the workbench. Selecting another file
replaces the buffer with that file's contents, so edits from the previous
selection are not carried over. With no selected file, it provides an editable
untitled buffer.

JavaScript/TypeScript, JSON, HTML, CSS, Python, and C/C++ files use the installed
CodeMirror language support. Other extensions use plain text. The selected file
name, detected language, and modified/saved state appear above the editor.

For a selected file with a save callback, use Save or Ctrl+S/Cmd+S to persist
the current contents. Successful saves and errors are reported in the panel;
failed saves leave the buffer marked as modified. Untitled buffers remain
editable but cannot be saved until a project file is selected. This panel does
not execute source files; Python execution remains in the separate Script IDE.
