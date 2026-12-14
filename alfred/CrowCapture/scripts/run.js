ObjC.import('Foundation');
ObjC.import('AppKit');

function emit(text) {
  var data = $(String(text) + '\n').dataUsingEncoding($.NSUTF8StringEncoding);
  $.NSFileHandle.fileHandleWithStandardOutput.writeData(data);
}

function env(name, fallback) {
  var value = $.NSProcessInfo.processInfo.environment.objectForKey(name);
  if (value.isNil()) return fallback;
  var text = ObjC.unwrap(value);
  return text && text.length ? text : fallback;
}

function uuid() {
  return ObjC.unwrap($.NSUUID.UUID.UUIDString).toLowerCase();
}

function isDirectory(path) {
  var isDir = Ref();
  var exists = $.NSFileManager.defaultManager.fileExistsAtPathIsDirectory(path, isDir);
  return exists && isDir[0];
}

function isFile(path) {
  var isDir = Ref();
  var exists = $.NSFileManager.defaultManager.fileExistsAtPathIsDirectory(path, isDir);
  return exists && !isDir[0];
}

function basename(path) {
  return path.split('/').pop();
}

function displayTitleForText(text) {
  var first = (text || '').split(/\r?\n/).filter(function (line) {
    return line.trim().length > 0;
  })[0] || '';
  first = first.replace(/^#{1,6}\s+/, '').replace(/^[-*+]\s+(\[[ xX]\]\s+)?/, '').trim();
  if (first.length > 80) first = first.substring(0, 77).trim() + '…';
  return first || 'Captured text';
}

function hostOf(url) {
  var parsed = $.NSURL.URLWithString(url);
  return parsed.host && !parsed.host.isNil() ? ObjC.unwrap(parsed.host) : url;
}

function stagingRoot() {
  var configured = env('CROW_CAPTURE_STAGING', '');
  var home = ObjC.unwrap($.NSHomeDirectory());
  if (configured.indexOf('~/') === 0) return home + configured.substring(1);
  if (configured) return configured;
  return home + '/Library/Application Support/Crow/Capture Staging';
}

function writeManifest(directory, manifest) {
  var path = directory + '/capture.json';
  var ok = $(JSON.stringify(manifest)).writeToFileAtomicallyEncodingError(path, true, $.NSUTF8StringEncoding, null);
  if (!ok) throw new Error('Could not write the capture manifest.');
}

function stageCapture(details, files) {
  var token = uuid();
  var root = stagingRoot();
  var directory = root + '/' + token;
  var manager = $.NSFileManager.defaultManager;
  if (!manager.createDirectoryAtPathWithIntermediateDirectoriesAttributesError(directory, true, $.NSDictionary.dictionary, null)) {
    throw new Error('Could not create Crow’s staging folder. Open Crow once, or set the staging folder in the workflow configuration.');
  }
  var manifestFiles = [];
  try {
    files.forEach(function (path, index) {
      if (isDirectory(path)) throw new Error('“' + basename(path) + '” is a folder. Select files instead.');
      if (!isFile(path)) throw new Error('“' + basename(path) + '” is missing or cannot be read.');
      var name = basename(path);
      var safe = name.replace(/[/:\\]/g, '-');
      if (safe.length > 120) safe = safe.substring(0, 120);
      if (!safe) safe = 'Attachment';
      var stagedName = (index + 1) + '-' + safe;
      var destination = directory + '/' + stagedName;
      if (!manager.copyItemAtPathToPathError(path, destination, null)) {
        throw new Error('“' + name + '” could not be copied into Crow’s staging folder.');
      }
      manifestFiles.push({ name: name, file: stagedName });
    });
    var manifest = {
      version: 1,
      requestID: details.requestId,
      title: details.title,
      origin: details.origin,
      body: details.body || null,
      url: details.url || null,
      link: details.link || null,
      newMarkdown: details.newMarkdown === true,
      files: manifestFiles
    };
    writeManifest(directory, manifest);
    return 'crow://add-card?staged=' + encodeURIComponent(token);
  } catch (error) {
    manager.removeItemAtPathError(directory, null);
    throw error;
  }
}

function openCaptureURL(url) {
  if (env('CROW_CAPTURE_DRY_RUN', '') === '1') {
    emit(url);
    return;
  }
  var cli = env('CROW_CAPTURE_CLI', '');
  if (cli) {
    var capture = $.NSTask.alloc.init;
    capture.launchPath = cli;
    capture.arguments = ['capture-url', url];
    capture.standardOutput = $.NSPipe.pipe;
    capture.standardError = $.NSPipe.pipe;
    capture.launch;
    capture.waitUntilExit;
    if (capture.terminationStatus !== 0) {
      var errorData = capture.standardError.fileHandleForReading.readDataToEndOfFile;
      var message = ObjC.unwrap($.NSString.alloc.initWithDataEncoding(errorData, $.NSUTF8StringEncoding));
      throw new Error(message || 'Crow could not capture this request. Check CROW_CAPTURE_CLI and CROW_WORKSPACE_PATH.');
    }
    return;
  }
  var task = $.NSTask.alloc.init;
  task.launchPath = '/usr/bin/open';
  task.arguments = ['-g', url];
  task.launch;
  task.waitUntilExit;
  if (task.terminationStatus !== 0) {
    throw new Error('Crow could not be opened. Install Crow and make sure it registers the crow:// URL scheme, or set CROW_CAPTURE_CLI to the portable crow binary.');
  }
}

function keywordURLAction(action) {
  var origin = action.origin || env('CROW_CAPTURE_ORIGIN', 'Alfred');
  var requestId = action.requestId || uuid();
  var params = [
    'origin=' + encodeURIComponent(origin),
    'requestId=' + encodeURIComponent(requestId)
  ];
  if (action.kind === 'linkage') {
    params.push('link=' + encodeURIComponent(action.link));
  } else if (action.kind === 'url') {
    params.push('url=' + encodeURIComponent(action.url));
    params.push('title=' + encodeURIComponent(action.title || hostOf(action.url)));
  } else {
    params.push('title=' + encodeURIComponent(action.title));
  }
  if (action.newMarkdown === true) params.push('newMarkdown=true');
  openCaptureURL('crow://add-card?' + params.join('&'));
  return null;
}

function universalAction(args) {
  var values = args.filter(function (value) { return String(value).trim().length > 0; });
  if (!values.length) throw new Error('Nothing was selected to capture.');

  var origin = env('CROW_CAPTURE_ORIGIN', 'Alfred');
  var requestId = uuid();
  var files = values.filter(isFile);
  var directories = values.filter(isDirectory);
  if (directories.length) throw new Error('Folders cannot be captured: ' + directories.map(basename).join(', '));
  var missing = values.filter(function (value) {
    return /^(~\/|\/)/.test(value) && !isFile(value) && !isDirectory(value);
  });
  if (missing.length) throw new Error('These files are missing or cannot be read: ' + missing.map(basename).join(', '));

  var details = {
    requestId: requestId,
    origin: origin,
    title: null,
    body: null,
    url: null,
    link: null,
    newMarkdown: false
  };

  if (files.length) {
    if (files.length > 20) throw new Error('Select at most 20 files for one capture.');
    details.title = files.length === 1 ? basename(files[0]) : files.length + ' files';
    return stageCapture(details, files);
  }

  var text = values.join('\n');
  if (values.length === 1 && /^https?:\/\/\S+$/i.test(text.trim())) {
    details.url = text.trim();
    details.title = hostOf(text.trim());
  } else if (values.length === 1 && /^linkage:\/\//i.test(text.trim())) {
    details.link = text.trim();
    details.title = null;
  } else {
    details.body = text;
    details.title = displayTitleForText(text);
  }
  return stageCapture(details, []);
}

function run(argv) {
  try {
    var first = argv.length ? String(argv[0]).trim() : '';
    if (first.charAt(0) === '{') {
      var action = JSON.parse(first);
      if (action && action.action === 'crow.keyword') {
        var message = keywordURLAction(action);
        if (message) emit(message);
        return;
      }
    }
    var stagedURL = universalAction(argv.map(String));
    if (stagedURL) openCaptureURL(stagedURL);
  } catch (error) {
    emit('Crow Capture: ' + String(error.message || error));
  }
}
