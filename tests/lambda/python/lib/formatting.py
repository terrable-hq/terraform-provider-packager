def message(request, name):
    return f"{request['method']} {request['path']} from {name}"
